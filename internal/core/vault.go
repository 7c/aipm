package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vaultlink"
)

// A project asks for access to a database or a server, and AIPM passes that on to the vault, a
// program of its own on a machine without agents. AIPM keeps what was asked for and how it stands,
// so that the board can show it and the project's agents hear of the answer. It approves nothing,
// and the login that comes back is sealed for the program that asked.

const (
	// While something is about to change the vault is asked this often, and while an access is only
	// open that often.
	vaultSoon  = 5 * time.Second
	vaultLater = 30 * time.Second
	// vaultLate is how long after its time an access may still be open before the human is told.
	vaultLate = 2 * time.Minute
)

// fromVault makes an answer of the vault one of AIPM's own.
func fromVault(err error) error {
	var e *vaultlink.Error
	if !errors.As(err, &e) {
		return err
	}
	if e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden {
		return &Error{http.StatusServiceUnavailable, "vault_refused", "the vault does not let this AIPM server in any more: the human has to connect it again"}
	}
	return &Error{e.Status, e.Code, e.Message}
}

// VaultLink says which vault this server is connected to, and how that is.
func (s *Service) VaultLink(ctx context.Context) gen.VaultLink {
	address, problem := s.vault.Address(), s.vault.Problem()
	if address == "" {
		return gen.VaultLink{Problem: nonEmpty(problem)}
	}
	state, problem := s.vault.State(ctx)
	return gen.VaultLink{Connected: true, Address: &address, State: &state, Problem: nonEmpty(problem)}
}

func nonEmpty(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// ConnectVault connects this server to a vault, if the vault lets it in.
func (s *Service) ConnectVault(ctx context.Context, in gen.VaultConnect) (gen.VaultLink, error) {
	s.vaultSync.Lock()
	err := s.vault.Connect(ctx, in.Address, in.Key)
	s.vaultSync.Unlock()
	if err != nil {
		return gen.VaultLink{}, fromVault(err)
	}
	link := s.VaultLink(ctx)
	return link, s.write(ctx, func(t *txn) error {
		return t.emit(ctx, evt{Type: "vault.connected", Actor: ownerHuman, Summary: "Connected to the vault at " + deref(link.Address, "")})
	})
}

// DisconnectVault forgets the vault. What is open there ends there.
func (s *Service) DisconnectVault(ctx context.Context) (gen.VaultLink, error) {
	s.vaultSync.Lock()
	was := s.vault.Address()
	err := s.vault.Forget()
	s.vaultSync.Unlock()
	if err != nil {
		return gen.VaultLink{}, err
	}
	link := s.VaultLink(ctx)
	if was == "" {
		return link, nil
	}
	return link, s.write(ctx, func(t *txn) error {
		if _, err := t.ExecContext(ctx, `UPDATE projects SET vault_shut = NULL WHERE vault_shut IS NOT NULL`); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "vault.disconnected", Actor: ownerHuman, Summary: "Disconnected from the vault at " + was})
	})
}

// Slug writes a title the way a command takes it: "Read the orders" is read-the-orders.
func Slug(title string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "-")
}

// packageList is what can be asked for, each with a name of its own that a command can take. A name
// that two of them could have belongs to neither: agents may write titles, and none of them is to
// take the name of a package that somebody else offers.
func packageList(packs []vaultgen.Package) []gen.VaultPackage {
	names := func(p vaultgen.Package) [2]string {
		title := Slug(p.Title)
		return [2]string{title, Slug(p.ServiceName) + "-" + title}
	}
	claims := map[string]int{}
	for _, p := range packs {
		for _, name := range names(p) {
			claims[name]++
		}
	}
	out := make([]gen.VaultPackage, 0, len(packs))
	for _, p := range packs {
		one := gen.VaultPackage{Id: p.Id, Slug: p.Id, Title: p.Title, ServiceName: p.ServiceName, Gives: p.Gives, MaxHours: p.MaxHours}
		if both := names(p); both[0] != "" && claims[both[0]] == 1 {
			one.Slug = both[0]
		} else if both[0] != "" && claims[both[1]] == 1 {
			one.Slug = both[1]
		}
		if by, ok := strings.CutSuffix(p.CreatedBy, coadminMark); ok {
			one.OfferedBy = &by
		}
		out = append(out, one)
	}
	return out
}

func findPackage(list []gen.VaultPackage, name string) (gen.VaultPackage, error) {
	name = strings.TrimSpace(name)
	var found []gen.VaultPackage
	for _, p := range list {
		if name == p.Id || strings.EqualFold(name, p.Slug) {
			return p, nil
		}
		if strings.EqualFold(name, p.Title) {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 0:
		return gen.VaultPackage{}, errNotFound("the vault offers nothing that is called %q: `aipm vault` lists what can be had", name)
	case 1:
		return found[0], nil
	}
	names := make([]string, len(found))
	for i, p := range found {
		names[i] = p.Slug
	}
	return gen.VaultPackage{}, errConflict("%q is there more than once: say %s", name, strings.Join(names, " or "))
}

const askQuery = `SELECT v.id, v.code, v.vault, v.project_id, p.handle, p.name, v.service, v.package, v.gives, v.hours, v.reason, v.session, v.status, v.needs_owner,
	v.asked_at, v.answered_at, v.answered_by, v.note, v.access_id, v.account, v.ends_at, v.ended_at, v.problem, v.asked_from
	FROM vault_asks v JOIN projects p ON p.id = v.project_id `

// askOpen are the statuses of an ask that is not over.
const askOpen = `('waiting', 'preparing', 'active', 'ending')`

type askRow struct {
	gen.VaultAsk
	access string // the vault's id of the access, once there is one
}

// asksWhere reads what was asked of the vault that is connected now.
func (s *Service) asksWhere(ctx context.Context, db q, where string, args ...any) ([]askRow, error) {
	rows, err := db.QueryContext(ctx, askQuery+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []askRow{}
	for rows.Next() {
		var a askRow
		var gives, asked string
		var session, answered, by, note, access, account, ends, ended, problem, from sql.NullString
		if err := rows.Scan(&a.Id, &a.Code, &a.Vault, &a.ProjectId, &a.ProjectHandle, &a.ProjectName, &a.ServiceName, &a.PackageTitle, &gives, &a.Hours, &a.Reason, &session,
			&a.Status, &a.NeedsHuman, &asked, &answered, &by, &note, &access, &account, &ends, &ended, &problem, &from); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(gives), &a.Gives); err != nil {
			return nil, err
		}
		a.AskedFrom, a.Session, a.AnsweredBy, a.Note, a.Account, a.Problem = strPtr(from), strPtr(session), strPtr(by), strPtr(note), strPtr(account), strPtr(problem)
		a.AskedAt, a.AnsweredAt, a.EndsAt, a.EndedAt, a.access = parseTS(asked), parseTSPtr(answered), parseTSPtr(ends), parseTSPtr(ended), access.String
		if a.Status == gen.AskActive && a.EndsAt != nil && s.now().Sub(*a.EndsAt) > vaultLate {
			a.NeedsHuman, a.Problem = true, ptr("Its time is up, but the vault has not ended it. Is it locked, or not running?")
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func plainAsks(rows []askRow) []gen.VaultAsk {
	out := make([]gen.VaultAsk, len(rows))
	for i, a := range rows {
		out[i] = a.VaultAsk
	}
	return out
}

// waitingAsks are those that wait for the human at the vault, oldest first.
func (s *Service) waitingAsks(ctx context.Context) ([]gen.VaultAsk, error) {
	rows, err := s.asksWhere(ctx, s.db, `WHERE v.vault = ? AND p.archived = 0 AND v.status IN `+askOpen+` ORDER BY v.asked_at, v.rowid`, s.vault.Address())
	return slices.DeleteFunc(plainAsks(rows), func(a gen.VaultAsk) bool { return !a.NeedsHuman }), err
}

// ProjectVault is what a project can ask for and what it asked for.
func (s *Service) ProjectVault(ctx context.Context, ref string) (gen.ProjectVault, error) {
	out := gen.ProjectVault{Packages: []gen.VaultPackage{}, Asks: []gen.VaultAsk{}}
	p, err := s.projectByRef(ctx, s.db, ref)
	if err != nil {
		return out, err
	}
	if out.Link = s.VaultLink(ctx); !out.Link.Connected {
		return out, nil
	}
	if state := *out.Link.State; state == gen.VaultOpen || state == gen.VaultLocked {
		packs, err := s.vault.Packages(ctx)
		if err == nil {
			out.Packages = packageList(packs)
		} else {
			out.Link = s.VaultLink(ctx) // it is not as it was a moment ago
		}
		_ = s.SyncVault(ctx) // what is known is shown either way
	}
	// All that is not over, however much was asked for since, and the newest of the rest.
	rows, err := s.asksWhere(ctx, s.db, `WHERE v.project_id = ?1 AND v.vault = ?2 AND (v.status IN `+askOpen+` OR v.rowid IN
		(SELECT o.rowid FROM vault_asks o WHERE o.project_id = ?1 AND o.vault = ?2 AND o.status NOT IN `+askOpen+` ORDER BY o.asked_at DESC, o.rowid DESC LIMIT 100))
		ORDER BY v.asked_at DESC, v.rowid DESC`, p.ID, s.vault.Address())
	out.Asks = plainAsks(rows)
	return out, err
}

// vaultAtStart tells a session that there is a vault, and what is open there for its project.
func (s *Service) vaultAtStart(ctx context.Context, db q, proj *projectRow) (string, error) {
	if s.vault.Address() == "" {
		return "", nil
	}
	text := "When you need a database or a server, ask the vault for access of your own with the aipm vault_ask tool (the vault tool lists what there is), and do not look for logins.\n"
	open, err := s.asksWhere(ctx, db, `WHERE v.project_id = ? AND v.vault = ? AND v.status = 'active' ORDER BY v.ends_at LIMIT 5`, proj.ID, s.vault.Address())
	for _, a := range open {
		if a.EndsAt != nil {
			text += fmt.Sprintf("Open access: %s until %s UTC. Use it with: aipm vault run %s -- <command>, or on a server: aipm vault ssh %s -- <command>. End it when you are done: aipm vault end %s\n",
				a.Code, a.EndsAt.UTC().Format("2006-01-02 15:04"), a.Code, a.Code, a.Code)
		}
	}
	return text, err
}

// AskVault passes on what a project asks for.
func (s *Service) AskVault(ctx context.Context, ref string, in gen.VaultAskCreate, c Caller) (gen.VaultAsk, error) {
	var none gen.VaultAsk
	session := c.Session
	p, err := s.projectByRef(ctx, s.db, ref)
	if err != nil {
		return none, err
	}
	s.vaultSync.Lock()
	defer s.vaultSync.Unlock()
	packs, err := s.vault.Packages(ctx)
	if err != nil {
		return none, s.waitForVault(ctx, p, session, err)
	}
	pack, err := findPackage(packageList(packs), in.Package)
	if err != nil {
		return none, err
	}
	address := s.vault.Address()
	r, err := s.vault.Ask(ctx, vaultgen.Ask{Project: vaultgen.Project{Handle: p.Handle, Name: p.Name}, PackageId: pack.Id, Hours: in.Hours, Reason: in.Reason, Recipient: in.Recipient, AskedFrom: nonEmpty(c.From)})
	if err != nil {
		if e := (*vaultlink.Error)(nil); !errors.As(err, &e) || e.Status == http.StatusServiceUnavailable {
			s.vaultLost = append(s.vaultLost, in.Recipient) // it may have arrived there all the same
		}
		return none, s.waitForVault(ctx, p, session, err)
	}
	gives, _ := json.Marshal(r.Gives)
	err = s.write(ctx, func(t *txn) error {
		var n int
		if err := t.QueryRowContext(ctx, `UPDATE projects SET vault_seq = vault_seq + 1, vault_shut = NULL WHERE id = ? RETURNING vault_seq`, p.ID).Scan(&n); err != nil {
			return err
		}
		code := fmt.Sprintf("V%d", n)
		now, answered := standing(r, nil), any(nil) // what the human allowed beforehand is granted already
		if now.answeredAt != nil {
			answered = ts(*now.answeredAt)
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO vault_asks (id, project_id, code, vault, service, package, gives, hours, reason, session, asked_from, status, needs_owner, asked_at, answered_at, answered_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.Id, p.ID, code, address, r.ServiceName, r.PackageTitle, string(gives), r.Hours, r.Reason,
			emptyNull(sessionField(session)), emptyNull(c.From), string(now.status), now.needsOwner, ts(s.now()), answered, emptyNull(now.answeredBy)); err != nil {
			return err
		}
		return t.emit(ctx, evt{Type: "vault.asked", Project: p, Session: sessionField(session), Actor: actorOf(session),
			Summary: fmt.Sprintf("Access asked for: “%s” on %s (%s) for %s", r.PackageTitle, r.ServiceName, code, hoursWords(r.Hours)), Data: map[string]any{"id": r.Id, "code": code}})
	})
	if err != nil {
		// Nobody would hear of the answer, and it may be granted already.
		s.vaultLost = append(s.vaultLost, in.Recipient)
		ctx := context.WithoutCancel(ctx)
		if requests, _, e := s.vault.All(ctx); e == nil {
			_ = s.takeBackLost(ctx, requests) // else later
		}
		return none, err
	}
	a, err := s.ask(ctx, p, r.Id)
	return a.VaultAsk, err
}

// waitForVault gives the error of an ask that failed. If nobody has opened the vault since it was started,
// the human is shown until then that the project waits for that.
func (s *Service) waitForVault(ctx context.Context, p *projectRow, session string, failed error) error {
	var e *vaultlink.Error
	if !errors.As(failed, &e) || e.Status != http.StatusLocked {
		return fromVault(failed)
	}
	err := s.write(ctx, func(t *txn) error {
		done, err := t.ExecContext(ctx, `UPDATE projects SET vault_shut = ? WHERE id = ? AND vault_shut IS NULL`, ts(s.now()), p.ID)
		if err != nil {
			return err
		}
		if n, err := done.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return t.emit(ctx, evt{Type: "vault.shut", Project: p, Session: sessionField(session), Actor: actorOf(session), Summary: "Access is needed, but nobody has opened the vault since it was started"})
	})
	if err != nil {
		return err
	}
	return &Error{e.Status, e.Code, e.Message + ". The human sees on the board that you need it, and you are told when it is open: ask again then"}
}

// vaultShut are the projects that wait for the vault to be opened, longest first.
func (s *Service) vaultShut(ctx context.Context) (*[]gen.VaultShut, error) {
	address := s.vault.Address()
	if address == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, handle, name, vault_shut FROM projects WHERE vault_shut IS NOT NULL AND archived = 0 ORDER BY vault_shut, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []gen.VaultShut
	for rows.Next() {
		one, since := gen.VaultShut{Vault: address}, ""
		if err := rows.Scan(&one.ProjectId, &one.ProjectHandle, &one.ProjectName, &since); err != nil {
			return nil, err
		}
		one.Since = parseTS(since)
		out = append(out, one)
	}
	if len(out) == 0 {
		return nil, rows.Err()
	}
	return &out, rows.Err()
}

// vaultOpened tells the projects that waited for it that the vault takes requests again, if it does.
func (s *Service) vaultOpened(ctx context.Context) error {
	shut, err := s.vaultShut(ctx)
	if err != nil || shut == nil {
		return err
	}
	if _, err := s.vault.Packages(ctx); err != nil {
		return fromVault(err)
	}
	return s.write(ctx, func(t *txn) error {
		for _, one := range *shut {
			p, err := s.projectByRef(ctx, t, one.ProjectId)
			if err != nil {
				return err
			}
			if _, err := t.ExecContext(ctx, `UPDATE projects SET vault_shut = NULL WHERE id = ?`, p.ID); err != nil {
				return err
			}
			if err := t.emit(ctx, evt{Type: "vault.opened", Project: p, Actor: "system", Summary: "The vault is open again"}); err != nil {
				return err
			}
			if _, err := s.queueMessage(ctx, t, p, "system", kindVault, "", "", "The vault is open again",
				fmt.Sprintf("[AIPM] The vault is open again. If you still need access for project %s, ask for it now. What there is: aipm vault", p.label()), ""); err != nil {
				return err
			}
		}
		return nil
	})
}

func hoursWords(n int) string {
	switch {
	case n == 1:
		return "1 hour"
	case n >= 48 && n%24 == 0:
		return fmt.Sprintf("%d days", n/24)
	}
	return fmt.Sprintf("%d hours", n)
}

// ask finds one of a project, by its code or id.
func (s *Service) ask(ctx context.Context, p *projectRow, ref string) (askRow, error) {
	rows, err := s.asksWhere(ctx, s.db, `WHERE v.project_id = ? AND v.vault = ? AND (v.id = ? OR v.code = ?)`, p.ID, s.vault.Address(), ref, strings.ToUpper(ref))
	if err != nil {
		return askRow{}, err
	}
	if len(rows) == 0 {
		return askRow{}, errNotFound("%s asked the vault for nothing that is called %s, such as V3", p.label(), ref)
	}
	return rows[0], nil
}

// openAsk is an ask that has not come to its end, as the vault sees it now.
func (s *Service) openAsk(ctx context.Context, ref, name string) (*projectRow, askRow, error) {
	p, err := s.projectByRef(ctx, s.db, ref)
	if err != nil {
		return nil, askRow{}, err
	}
	if _, err := s.ask(ctx, p, name); err != nil {
		return nil, askRow{}, err
	}
	if err := s.SyncVault(ctx); err != nil {
		return nil, askRow{}, err
	}
	a, err := s.ask(ctx, p, name)
	switch {
	case err != nil:
	case a.Status == gen.AskDeclined:
		err = errConflict("access %s was declined", a.Code)
	case a.Status == gen.AskTakenBack:
		err = errConflict("access %s was taken back before anybody answered", a.Code)
	case a.Status == gen.AskFailed:
		err = errConflict("access %s was granted, but its account could not be made", a.Code)
	case a.Status == gen.AskEnding && deref(a.Problem, "") == askLookThere: // the human says when it is over
	case a.Status == gen.AskEnding, a.Status == gen.AskEnded:
		err = errConflict("access %s has ended", a.Code)
	}
	return p, a, err
}

// CollectVaultLogin fetches the login of an open access, sealed for the program that asked.
func (s *Service) CollectVaultLogin(ctx context.Context, ref, name string) (gen.VaultSealedLogin, error) {
	var out gen.VaultSealedLogin
	_, a, err := s.openAsk(ctx, ref, name)
	switch {
	case err != nil:
		return out, err
	case a.Status == gen.AskWaiting:
		return out, errConflict("nobody has answered access %s yet", a.Code)
	case a.Status == gen.AskPreparing:
		return out, errConflict("the account of access %s is still being made", a.Code)
	case a.Status == gen.AskEnding:
		return out, errConflict("access %s has ended", a.Code)
	}
	out.Sealed, err = s.vault.Login(ctx, a.access)
	return out, fromVault(err)
}

// EndVaultAsk ends an access before its time, or takes a request back.
func (s *Service) EndVaultAsk(ctx context.Context, ref, name string, c Caller) (gen.VaultAsk, error) {
	var none gen.VaultAsk
	p, a, err := s.openAsk(ctx, ref, name)
	if err != nil {
		return none, err
	}
	words := "taken back"
	if a.Status == gen.AskWaiting {
		err = s.vault.TakeBack(ctx, a.Id)
	} else {
		words, err = "ended", s.vault.End(ctx, a.access)
	}
	if e := (*vaultlink.Error)(nil); c.Human && errors.As(err, &e) && e.Status == http.StatusNotFound {
		// The vault forgot it, and the human was asked to look there.
		err = s.settle(ctx, a, standsAt{status: gen.AskEnded, itself: true, problem: askForgotten})
	}
	if err != nil {
		return none, fromVault(err)
	}
	if err := s.write(ctx, func(t *txn) error {
		return t.emit(ctx, evt{Type: "vault.end", Project: p, Session: sessionField(c.Session), Actor: c.Name(),
			Summary: fmt.Sprintf("Access “%s” on %s (%s) %s", a.PackageTitle, a.ServiceName, a.Code, words), Data: map[string]any{"id": a.Id, "code": a.Code}})
	}); err != nil {
		return none, err
	}
	if err := s.SyncVault(ctx); err != nil {
		return none, err
	}
	a, err = s.ask(ctx, p, a.Id)
	return a.VaultAsk, err
}

// endAsksOf ends all that a project has open at the vault.
func (s *Service) endAsksOf(ctx context.Context, ref string) error {
	p, err := s.projectByRef(ctx, s.db, ref)
	if err != nil {
		return err
	}
	open, err := s.asksWhere(ctx, s.db, `WHERE v.project_id = ? AND v.vault = ? AND v.status IN ('waiting', 'preparing', 'active')`, p.ID, s.vault.Address())
	if err != nil {
		return err
	}
	for _, a := range open {
		if _, err := s.EndVaultAsk(ctx, p.Handle, a.Id, Caller{Human: true}); err != nil {
			if now, e := s.ask(ctx, p, a.Id); e == nil && (now.Status == gen.AskEnding || askRank[now.Status] == askRank[gen.AskEnded]) {
				continue // it was over already
			}
			return errConflict("%s has access %s at the vault, and that cannot be ended now: %v. Open the vault and try again, or disconnect it if it is gone for good", p.label(), a.Code, err)
		}
	}
	return nil
}

const (
	askForgotten = "The vault does not know it any more under the key of this server."
	askLookThere = askForgotten + " Look there whether it is still open, and end it there. Then mark it as ended here."
)

// forgotten is how an ask stands of which the vault says that there is none. That is so after this
// server was let in anew: what was granted under its old key can still be open. Requests that waited
// are not, the vault declined them when it took the old key away.
func (s *Service) forgotten(a askRow) standsAt {
	over := standsAt{status: gen.AskEnded, problem: askForgotten}
	if a.Status == gen.AskWaiting {
		return over
	}
	ends := a.AskedAt
	if a.AnsweredAt != nil {
		ends = *a.AnsweredAt
	}
	ends = ends.Add(time.Duration(a.Hours) * time.Hour)
	if a.EndsAt != nil {
		ends = *a.EndsAt
	}
	if s.now().Sub(ends) > vaultLate {
		over.onTime = true
		return over
	}
	return standsAt{status: a.Status, needsOwner: true, problem: askLookThere}
}

// standsAt is what the vault says about a request, in AIPM's words.
type standsAt struct {
	status     gen.VaultAskStatus
	needsOwner bool
	// Who answered it, for good: a grant stays the one's who gave it, whoever ends it.
	answeredBy string
	// Who answered or ended it last: the human, a standing approval of theirs, the project itself through
	// this server, its time, or else, if somebody is known at all, a co-admin.
	byHuman, beforehand, itself, onTime, somebody bool
	note, access, account                         string
	problem                                       string
	answeredAt, endsAt, endedAt                   *time.Time
}

const coadminMark = " (co-admin)"

// Beforehand is who granted what the human had allowed beforehand, in the vault's words and in AIPM's.
const Beforehand = "standing approval"

// nameAt is a name that the vault gives, as AIPM writes it.
func nameAt(by string) string {
	if by == "owner" {
		return ownerHuman
	}
	name := []rune(strings.TrimSuffix(by, coadminMark))
	return string(name[:min(len(name), 60)])
}

func standing(r vaultgen.Request, a *vaultgen.Access) standsAt {
	by := deref(r.AnsweredBy, "")
	if by == "" && a != nil {
		by = a.GrantedBy // it was granted after the vault said how the request stands
	}
	out := standsAt{status: gen.AskWaiting, needsOwner: true, answeredBy: nameAt(by), somebody: by != "", byHuman: by == "owner", beforehand: by == Beforehand, itself: by == r.ClientName,
		note: deref(r.Note, ""), answeredAt: r.AnsweredAt}
	switch {
	case r.Status == vaultgen.RequestDeclined && out.itself:
		out.status, out.needsOwner = gen.AskTakenBack, false
	case r.Status == vaultgen.RequestDeclined:
		out.status, out.needsOwner = gen.AskDeclined, false
	case r.Status == vaultgen.RequestApproved:
		out.status, out.needsOwner = gen.AskPreparing, false
	}
	if a == nil {
		return out
	}
	// Why something did not work is not passed on: it is what the service said to its admin.
	out.access, out.account, out.needsOwner = a.Id, a.Account, a.NeedsOwner
	if a.Problem != nil && !a.NeedsOwner {
		out.problem = "The vault's page says why, to the human."
	}
	out.endsAt, out.endedAt = &a.EndsAt, a.EndedAt
	switch a.State {
	case vaultgen.AccessActive:
		out.status = gen.AskActive
	case vaultgen.AccessEnding:
		out.status = gen.AskEnding
	case vaultgen.AccessEnded:
		out.status = gen.AskEnded
	case vaultgen.AccessFailed:
		out.status = gen.AskFailed
	}
	if out.status == gen.AskEnding || out.status == gen.AskEnded {
		ended := deref(a.EndedBy, "")
		out.somebody, out.byHuman, out.beforehand, out.itself, out.onTime = ended != "", ended == "owner", false, ended == r.ClientName, ended == "time"
	}
	return out
}

// how far an ask has come. What the vault said a moment ago never takes it back.
var askRank = map[gen.VaultAskStatus]int{gen.AskWaiting: 0, gen.AskPreparing: 1, gen.AskActive: 2, gen.AskEnding: 3,
	gen.AskDeclined: 4, gen.AskTakenBack: 4, gen.AskEnded: 4, gen.AskFailed: 4}

// SyncVault asks the vault how things stand and tells the projects what changed. Without anything
// open it asks nothing.
func (s *Service) SyncVault(ctx context.Context) error {
	s.vaultSync.Lock()
	defer s.vaultSync.Unlock()
	address := s.vault.Address()
	if address == "" {
		return nil
	}
	if err := s.vaultOpened(ctx); err != nil {
		return err
	}
	open, err := s.asksWhere(ctx, s.db, `WHERE v.vault = ? AND v.status IN `+askOpen, address)
	if err != nil || len(open)+len(s.vaultLost) == 0 {
		return err
	}
	requests, accesses, err := s.vault.All(ctx)
	if err != nil {
		return fromVault(err)
	}
	of, made := map[string]vaultgen.Request{}, map[string]*vaultgen.Access{}
	for _, r := range requests {
		of[r.Id] = r
	}
	for i := range accesses {
		made[accesses[i].RequestId] = &accesses[i]
	}
	if err := s.takeBackLost(ctx, requests); err != nil {
		return fromVault(err)
	}
	for _, a := range open {
		r, known := of[a.Id]
		if !known { // an older one than the list goes back to, or one that the vault has lost
			if r, err = s.vault.Request(ctx, a.Id); err != nil {
				var e *vaultlink.Error
				if errors.As(err, &e) && e.Status == http.StatusNotFound {
					if err := s.settle(ctx, a, s.forgotten(a)); err != nil {
						return err
					}
					continue
				}
				return fromVault(err)
			}
			if r.AccessId != nil && made[a.Id] == nil {
				continue // it is open, and too old for the list of accesses: its end is written there
			}
		}
		if err := s.settle(ctx, a, standing(r, made[a.Id])); err != nil {
			return err
		}
	}
	return nil
}

// takeBackLost ends what the vault has and this server never heard of, because the answer was lost.
func (s *Service) takeBackLost(ctx context.Context, requests []vaultgen.Request) error {
	for _, r := range requests {
		if !slices.Contains(s.vaultLost, r.Recipient) {
			continue
		}
		var err error
		switch {
		case r.Status == vaultgen.RequestWaiting:
			err = s.vault.TakeBack(ctx, r.Id)
		case r.AccessId != nil:
			err = s.vault.End(ctx, *r.AccessId)
		}
		if err != nil {
			return err
		}
	}
	s.vaultLost = nil
	return nil
}

// settle writes down how an ask stands now, and tells the project if that is news.
func (s *Service) settle(ctx context.Context, was askRow, now standsAt) error {
	return s.write(ctx, func(t *txn) error {
		p, err := s.projectByRef(ctx, t, was.ProjectId)
		if err != nil {
			return err
		}
		// How it is written down, and not how it is shown: that depends on the clock too.
		var status, problem string
		var needsOwner bool
		if err := t.QueryRowContext(ctx, `SELECT status, needs_owner, COALESCE(problem, '') FROM vault_asks WHERE id = ?`, was.Id).Scan(&status, &needsOwner, &problem); err != nil {
			return err
		}
		old := gen.VaultAskStatus(status)
		if askRank[now.status] < askRank[old] {
			return nil
		}
		endsAt, answered, ended := any(nil), any(nil), any(nil)
		for to, at := range map[*any]*time.Time{&endsAt: now.endsAt, &answered: now.answeredAt, &ended: now.endedAt} {
			if at != nil {
				*to = ts(*at)
			}
		}
		if now.status == gen.AskEnded && ended == nil {
			ended = ts(s.now())
		}
		if _, err := t.ExecContext(ctx, `UPDATE vault_asks SET status = ?, needs_owner = ?, answered_at = COALESCE(?, answered_at), answered_by = COALESCE(answered_by, ?), note = ?,
			access_id = COALESCE(?, access_id), account = COALESCE(?, account), ends_at = COALESCE(?, ends_at), ended_at = ?, problem = ? WHERE id = ?`,
			string(now.status), now.needsOwner, answered, emptyNull(now.answeredBy), emptyNull(now.note), emptyNull(now.access), emptyNull(now.account), endsAt, ended, emptyNull(now.problem), was.Id); err != nil {
			return err
		}
		if now.status == old && now.needsOwner == needsOwner && now.problem == problem {
			return nil
		}
		actor := "system"
		if now.byHuman {
			actor = ownerHuman
		}
		if err := t.emit(ctx, evt{Type: "vault.changed", Project: p, Actor: actor, Data: map[string]any{"id": was.Id, "code": was.Code, "status": string(now.status)},
			Summary: fmt.Sprintf("Access “%s” on %s (%s): %s", was.PackageTitle, was.ServiceName, was.Code, askWords[now.status])}); err != nil {
			return err
		}
		body, text := vaultNews(p, was.Code, old, now)
		if text == "" {
			return nil
		}
		_, err = s.queueMessage(ctx, t, p, actor, kindVault, "", "", body, text, "")
		return err
	})
}

var askWords = map[gen.VaultAskStatus]string{gen.AskWaiting: "waits for an answer", gen.AskPreparing: "granted, its account is being made", gen.AskActive: "open",
	gen.AskEnding: "ending", gen.AskEnded: "ended", gen.AskDeclined: "declined", gen.AskTakenBack: "taken back", gen.AskFailed: "its account could not be made"}

// vaultNews is what the agents of a project are told about an ask, if anything. The words come from
// AIPM, and from the human if they wrote some. What an agent wrote is not among them, nor what only
// the vault says: not the title of the package, not what a co-admin says and not its name, only where
// they can be read.
func vaultNews(p *projectRow, code string, old gen.VaultAskStatus, now standsAt) (body, text string) {
	who := "The human"
	if !now.byHuman {
		who = "A co-admin, an agent that the human let decide,"
	}
	about := fmt.Sprintf("access %s for project %s", code, p.label())
	switch {
	case now.status == old, now.status == gen.AskPreparing, now.status == gen.AskTakenBack:
		return "", ""
	case now.status == gen.AskActive:
		granted := fmt.Sprintf("%s granted %s. It", who, about)
		if now.beforehand {
			granted = fmt.Sprintf("The human allowed this beforehand: %s", about)
		}
		return fmt.Sprintf("Access %s is open", code), fmt.Sprintf("[AIPM] %s is open until %s UTC.\n"+
			"Run what needs it with: aipm vault run %s -- <command>. That command finds the login in its environment, as ACCESS_USER, ACCESS_PASSWORD and so on. On a server run it with: aipm vault ssh %s -- <command>. "+
			"Do not print it, and write it nowhere. When you are done, end it: aipm vault end %s", granted, now.endsAt.UTC().Format("2006-01-02 15:04"), code, code, code)
	case now.status == gen.AskDeclined:
		text = fmt.Sprintf("[AIPM] %s declined %s.", who, about)
		if now.note != "" && now.byHuman {
			return fmt.Sprintf("Access %s was declined: %s", code, now.note), text + "\nThey add:\n" + now.note
		}
		if now.note != "" {
			text += " `aipm vault` shows what it says about that."
		}
		return fmt.Sprintf("Access %s was declined", code), text
	case now.status == gen.AskFailed:
		return fmt.Sprintf("Access %s could not be made", code), fmt.Sprintf("[AIPM] %s was granted, but its account could not be made. The human sees why at the vault.", upperFirst(about))
	case now.itself, old == gen.AskEnding, old == gen.AskActive && now.onTime:
		return "", ""
	case !now.somebody || askRank[old] < askRank[gen.AskActive]:
		return fmt.Sprintf("Access %s has ended", code), fmt.Sprintf("[AIPM] %s has ended before its time was up or before it could be used. Ask again if you still need it.", upperFirst(about))
	default:
		return fmt.Sprintf("Access %s was ended", code), fmt.Sprintf("[AIPM] %s ended %s before its time. Its login no longer works. Ask again only if you still need it.", who, about)
	}
}

func upperFirst(v string) string { return strings.ToUpper(v[:1]) + v[1:] }

// vaultRhythm says when to look at the vault: soon while something is asked, else rarely.
type vaultRhythm struct {
	next   time.Time
	failed bool
}

func (r *vaultRhythm) due(at time.Time, busy bool) bool {
	return busy && !r.failed || !at.Before(r.next)
}

func (r *vaultRhythm) looked(at time.Time, busy bool, err error) {
	r.failed = err != nil
	if r.failed || !busy {
		r.next = at.Add(vaultLater - vaultSoon/2)
	}
}

// RunVault keeps what projects asked for up to date until ctx ends.
func (s *Service) RunVault(ctx context.Context) {
	tick := time.NewTicker(vaultSoon)
	defer tick.Stop()
	var rhythm vaultRhythm
	for {
		select {
		case <-ctx.Done():
			return
		case at := <-tick.C:
			var busy bool
			_ = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM vault_asks WHERE vault = ? AND status IN ('waiting', 'preparing', 'ending'))
				OR EXISTS (SELECT 1 FROM projects WHERE vault_shut IS NOT NULL AND archived = 0)`, s.vault.Address()).Scan(&busy)
			if rhythm.due(at, busy) {
				rhythm.looked(at, busy, s.SyncVault(ctx))
			}
		}
	}
}
