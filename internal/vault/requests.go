package vault

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
	"golang.org/x/crypto/nacl/box"
)

var projectRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// How many requests of one project, and of all projects of one AIPM server, may wait at a time. An
// agent can name other projects than its own, so the first number alone holds nobody.
const (
	mostWaiting     = 20
	mostWaitingEach = 100
)

type requestRow struct {
	id, clientID, clientName, project, projectName string
	packageID, packageTitle, serviceID, service    string
	kind                                           string
	rights                                         driver.Values
	hours                                          int
	reason, recipient, status, asked               string
	answered, answeredBy, note, access, from       sql.NullString
	offeredBy                                      string
	rawRights                                      string // as the file has them
}

// fields are what was asked: all that an answer relies on.
func (r *requestRow) fields() []string {
	return []string{r.clientID, r.project, r.projectName, r.packageID, r.packageTitle, r.serviceID, r.rawRights, strconv.Itoa(r.hours), r.reason, r.recipient, r.from.String, r.offeredBy}
}

const requestQuery = `SELECT r.id, r.client_id, k.name, r.project, r.project_name, r.package_id, r.package_title, r.service_id, s.name, s.driver,
	r.rights, r.hours, r.reason, r.recipient, r.status, r.asked_at, r.answered_at, r.answered_by, r.note, a.id, r.asked_from, r.offered_by
	FROM requests r JOIN keys k ON k.id = r.client_id JOIN services s ON s.id = r.service_id LEFT JOIN accesses a ON a.request_id = r.id `

func requestsIn(ctx context.Context, q querier, where string, args ...any) ([]*requestRow, error) {
	rows, err := q.QueryContext(ctx, requestQuery+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*requestRow
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanRequest(rows *sql.Rows) (*requestRow, error) {
	var r requestRow
	if err := rows.Scan(&r.id, &r.clientID, &r.clientName, &r.project, &r.projectName, &r.packageID, &r.packageTitle, &r.serviceID, &r.service, &r.kind,
		&r.rawRights, &r.hours, &r.reason, &r.recipient, &r.status, &r.asked, &r.answered, &r.answeredBy, &r.note, &r.access, &r.from, &r.offeredBy); err != nil {
		return nil, err
	}
	r.rights = readRights(r.rawRights)
	return &r, nil
}

// readRights reads what an entry gives. Somebody may have made one unreadable: that entry does not
// count then, and must not keep the vault from working with the others.
func readRights(raw string) driver.Values {
	out := driver.Values{}
	if json.Unmarshal([]byte(raw), &out) != nil {
		return driver.Values{}
	}
	return out
}

func (v *Vault) gives(kind string, rights driver.Values) []string {
	if d := v.drivers[kind]; d != nil {
		return d.Gives(rights)
	}
	return []string{}
}

func (v *Vault) buildRequest(ctx context.Context, c Caller, r *requestRow) vaultgen.Request {
	return vaultgen.Request{Id: r.id, Project: vaultgen.Project{Handle: r.project, Name: r.projectName}, ClientName: r.clientName,
		PackageId: r.packageID, PackageTitle: r.packageTitle, ServiceName: r.service, Gives: v.gives(r.kind, r.rights), Hours: r.hours, Reason: r.reason,
		Status: vaultgen.RequestStatus(r.status), AskedAt: parseTS(r.asked), AnsweredAt: timePtr(r.answered), AnsweredBy: textPtr(r.answeredBy),
		AskedFrom: textPtr(r.from), Recipient: r.recipient, Note: textPtr(r.note), AccessId: textPtr(r.access), Barred: v.barred(ctx, c, r), GivesSaidBy: saidBy(r.kind, r.offeredBy)}
}

// saidBy names the co-admin who wrote the words about what is given, when the vault only repeats
// them: for a service by hand there is nothing it could check them against.
func saidBy(kind, offeredBy string) *string {
	if kind != driver.ByHand || offeredBy == (Caller{Role: vaultgen.RoleOwner}).said() {
		return nil
	}
	return &offeredBy
}

// request finds one that the caller may see: an AIPM server sees only its own.
func (v *Vault) request(ctx context.Context, c Caller, id string) (*requestRow, error) {
	if c.Role != vaultgen.RoleClient {
		if err := ownerOrCoadmin(c); err != nil {
			return nil, err
		}
	}
	found, err := requestsIn(ctx, v.db, `WHERE r.id = ?`, id)
	if err == nil && (len(found) == 0 || c.Role == vaultgen.RoleClient && found[0].clientID != c.ID) {
		err = notFound("there is no such request")
	}
	if err != nil {
		return nil, err
	}
	return found[0], nil
}

// GetRequest reads one request.
func (v *Vault) GetRequest(ctx context.Context, c Caller, id string) (vaultgen.Request, error) {
	r, err := v.request(ctx, c, id)
	if err != nil {
		return vaultgen.Request{}, err
	}
	return v.buildRequest(ctx, c, r), nil
}

// ListRequests lists those that wait first, and the newest first among them.
func (v *Vault) ListRequests(ctx context.Context, c Caller, status vaultgen.RequestStatus, project string) ([]vaultgen.Request, error) {
	where, args := `WHERE (? = '' OR r.status = ?) AND (? = '' OR r.project = ?)`, []any{string(status), string(status), project, project}
	if c.Role == vaultgen.RoleClient {
		where, args = where+` AND r.client_id = ?`, append(args, c.ID)
	} else if err := ownerOrCoadmin(c); err != nil {
		return nil, err
	}
	found, err := requestsIn(ctx, v.db, where+` ORDER BY r.status = 'waiting' DESC, r.asked_at DESC, r.rowid DESC LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	out := make([]vaultgen.Request, len(found))
	for i, r := range found {
		out[i] = v.buildRequest(ctx, c, r)
	}
	return out, nil
}

// recipientKey reads the public key that a login is sealed for.
func recipientKey(text string) (*[32]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || len(raw) != 32 || [32]byte(raw) == [32]byte{} {
		return nil, invalid("the recipient has to be a public key: 32 bytes in base64url")
	}
	return (*[32]byte)(raw), nil
}

// sealFor seals a login for the program that asked. The vault cannot open it again.
func sealFor(recipient string, login driver.Values) (string, error) {
	key, err := recipientKey(recipient)
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(login)
	defer clear(raw)
	sealed, err := box.SealAnonymous(nil, raw, key, rand.Reader)
	return base64.RawURLEncoding.EncodeToString(sealed), err
}

// Ask is a project's wish for a package, passed on by its AIPM server.
func (v *Vault) Ask(ctx context.Context, c Caller, in vaultgen.Ask) (vaultgen.Request, error) {
	none := vaultgen.Request{}
	if c.Role != vaultgen.RoleClient {
		return none, denied("projects ask through their AIPM server")
	}
	if !projectRe.MatchString(in.Project.Handle) {
		return none, invalid("say which project asks")
	}
	name, err := title("the name of the project", in.Project.Name, 80)
	if err != nil {
		return none, err
	}
	reason, err := title("the reason", in.Reason, 500)
	if err != nil {
		return none, err
	}
	if _, err := recipientKey(in.Recipient); err != nil {
		return none, err
	}
	from := ""
	if in.AskedFrom != nil {
		if from, err = title("the name of the machine", *in.AskedFrom, 100); err != nil {
			return none, err
		}
	}
	p, err := v.pack(ctx, in.PackageId)
	if err != nil {
		return none, err
	}
	s, err := v.service(ctx, p.serviceID)
	if err != nil {
		return none, err
	}
	d, err := v.driver(s.kind)
	if err != nil {
		return none, err
	}
	if in.Hours < 1 || in.Hours > p.maxHours {
		return none, invalid("“%s” can be had for %s at most", p.title, span(p.maxHours))
	}
	if err := underCeiling(s, d, p.rights, in.Hours); err != nil {
		return none, err
	}
	var n, all int
	if err := v.db.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN project = ? THEN 1 END), COUNT(*) FROM requests WHERE client_id = ? AND status = 'waiting'`, in.Project.Handle, c.ID).Scan(&n, &all); err != nil {
		return none, err
	}
	if n >= mostWaiting {
		return none, conflict("%d requests of this project wait already: take some back first", n)
	}
	if all >= mostWaitingEach {
		return none, conflict("%d requests of this AIPM server wait already: some have to be answered first", all)
	}
	id := newID("req")
	row := &requestRow{id: id, clientID: c.ID, project: in.Project.Handle, projectName: name, packageID: p.id, packageTitle: p.title, serviceID: s.id, rights: p.rights, rawRights: p.rawRights,
		hours: in.Hours, reason: reason, recipient: in.Recipient, from: sql.NullString{String: from}, offeredBy: p.by}
	if err := v.change(ctx, func(t *change) error {
		err := v.sameKey(ctx, t, c)
		if err == nil {
			err = t.keep("request", id, row.fields()...)
		} else if errors.Is(err, errLocked) { // it counts from when the vault is opened and knows who asked
			v.mu.Lock()
			v.asked[id] = askedMeanwhile{row, c}
			v.mu.Unlock()
			err = nil
		}
		if err != nil {
			return err
		}
		if err := v.stillOffered(ctx, t, row); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO requests (id, client_id, project, project_name, package_id, package_title, service_id, rights, hours, reason, recipient, asked_from, offered_by, status, asked_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'waiting', ?)`, id, c.ID, in.Project.Handle, name, p.id, p.title, s.id, p.rawRights, in.Hours, reason, in.Recipient, nullable(from), p.by, ts(v.now())); err != nil {
			return err
		}
		return v.note(ctx, t, c, "request.ask", in.Project.Handle, "“%s” asks for “%s” on “%s” for %s", name, p.title, s.name, span(in.Hours))
	}); err != nil {
		v.mu.Lock()
		delete(v.asked, id)
		v.mu.Unlock()
		return none, err
	}
	return v.GetRequest(ctx, c, id)
}

func stillWaits(r *requestRow) error {
	if r.status != string(vaultgen.RequestWaiting) {
		return conflict("this request is %s already", r.status)
	}
	return nil
}

// Decline says no to a request. The AIPM server that passed it on takes it back the same way.
func (v *Vault) Decline(ctx context.Context, c Caller, id string, note *string) (vaultgen.Done, error) {
	none := vaultgen.Done{}
	r, err := v.request(ctx, c, id)
	if err != nil {
		return none, err
	}
	if c.Role == vaultgen.RoleCoadmin {
		g, err := v.limits(ctx, v.db, c)
		if err != nil {
			return none, err
		}
		if err := itsBusiness(g, r); err != nil {
			return none, err
		}
	}
	if err := stillWaits(r); err != nil {
		return none, err
	}
	why := ""
	if note != nil && strings.TrimSpace(*note) != "" {
		if why, err = title("the note", *note, 500); err != nil {
			return none, err
		}
	}
	return vaultgen.Done{Id: id}, v.change(ctx, func(t *change) error {
		t.drop("request", id)
		res, err := t.ExecContext(ctx, `UPDATE requests SET status = 'declined', answered_at = ?, answered_by = ?, note = ? WHERE id = ? AND status = 'waiting'`,
			ts(v.now()), c.said(), nullable(why), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return conflict("this request was answered meanwhile")
		}
		v.mu.Lock()
		delete(v.asked, id)
		v.mu.Unlock()
		what := "The request of “%s” for “%s” was declined"
		if c.Role == vaultgen.RoleClient {
			what = "“%s” took back its request for “%s”"
		}
		return v.note(ctx, t, c, "request.decline", r.project, what, r.projectName, r.packageTitle)
	})
}

// declineWhere declines all waiting requests that a condition names.
func (v *Vault) declineWhere(ctx context.Context, t *change, by Caller, why, where string, args ...any) error {
	return t.dropAll(ctx, "request", `UPDATE requests SET status = 'declined', answered_at = ?, answered_by = ?, note = ? WHERE status = 'waiting' AND `+where+` RETURNING id`,
		append([]any{ts(v.now()), by.said(), why}, args...)...)
}

// believed says whether a request is still what was asked: above all for whom its login is sealed.
func (v *Vault) believed(r *requestRow) error {
	err := v.valid("request", r.id, r.fields()...)
	if errors.Is(err, errForeign) {
		return conflict("the vault cannot tell whether this request is still what was asked: the vault was started twice around it and was not opened in between, or somebody changed the vault's file. Decline it, and let the project ask again")
	}
	return err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Approve gives a project what it asked for, for as long as it asked or shorter.
func (v *Vault) Approve(ctx context.Context, c Caller, id string, in vaultgen.Approve) (vaultgen.Done, error) {
	none := vaultgen.Done{}
	if err := ownerOrCoadmin(c); err != nil {
		return none, denied("only the owner of the vault approves, or a co-admin with that right")
	}
	r, err := v.request(ctx, c, id)
	if err != nil {
		return none, err
	}
	if err := stillWaits(r); err != nil {
		return none, err
	}
	hours := deref(in.Hours, r.hours)
	if hours < 1 || hours > r.hours {
		return none, invalid("it asked for %s: you can give that or a shorter time", span(r.hours))
	}
	if err := v.believed(r); err != nil {
		return none, err
	}
	s, err := v.service(ctx, r.serviceID)
	if err != nil {
		return none, err
	}
	asks, err := v.rightKey(ctx, v.db, kindClient, r.clientID)
	if err != nil {
		return none, err
	}
	r.clientName, r.service, r.kind = asks.name, s.name, s.kind // only r itself was checked so far
	d, err := v.driver(s.kind)
	if err != nil {
		return none, err
	}
	if err := underCeiling(s, d, r.rights, hours); err != nil {
		return none, err
	}
	// The sentence is the vault's own. What others have named, or said, stands below it.
	yes := true
	gets := vaultgen.Detail{Label: "It gets", Text: strings.Join(d.Gives(r.rights), "; ")}
	if who := saidBy(r.kind, r.offeredBy); who != nil {
		gets.Label, gets.SaidByAgent = "What you are to make by hand, in the words of "+*who, &yes
	}
	details := []vaultgen.Detail{
		gets,
		{Label: "On", Text: s.name + ", " + s.address},
		{Label: "Project", Text: r.projectName + " (" + r.project + ") of " + r.clientName},
		{Label: "Package", Text: r.packageTitle},
	}
	if r.from.String != "" {
		details = append(details, vaultgen.Detail{Label: "Asked from", Text: r.from.String + ", says " + r.clientName})
	}
	return v.perform(ctx, c, &operation{
		name: "Approve", summary: fmt.Sprintf("Give a project this access for %s.", span(hours)),
		details: append(details, vaultgen.Detail{Label: "Its agent says", Text: r.reason, SaidByAgent: &yes}),
		within: func(ctx context.Context, by Caller) error {
			return v.mayGrant(ctx, v.db, by, r, hours) // the early no: begin looks again
		},
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			access, err := v.begin(ctx, by, r, hours, func(q querier) error {
				now, err := v.rightService(ctx, q, s.id)
				if err != nil {
					return err
				}
				if now.name != s.name || now.address != s.address {
					return conflict("the service “%s” was changed meanwhile: look at the request again", s.name)
				}
				return underCeiling(now, d, r.rights, hours) // it may be lower by now
			})
			if err != nil {
				return none, err
			}
			return vaultgen.Done{Id: access.id}, v.make(ctx, access)
		},
	})
}
