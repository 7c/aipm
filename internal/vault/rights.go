package vault

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
)

// The keys of co-admins and of AIPM servers. What a co-admin may do is read from the database for
// every call, so a change or the end of its key counts at once.

const (
	kindCoadmin = "coadmin"
	kindClient  = "client"
	// KeyPrefix begins every key, so that logs can leave one out that got into them.
	KeyPrefix = "aipm_vault_"
)

// Key says who a key belongs to.
func (v *Vault) Key(ctx context.Context, key string) (Caller, bool) {
	nobody := Caller{Role: vaultgen.RoleNone}
	if !strings.HasPrefix(key, KeyPrefix) {
		return nobody, false
	}
	hash := sha256.Sum256([]byte(key))
	var k keyRow
	err := v.steady(func() error {
		found, err := v.keysIn(ctx, v.db, `hash = ? AND removed_at IS NULL`, hash[:])
		if err != nil {
			return err
		}
		if len(found) != 1 {
			return errForeign
		}
		k = found[0]
		return v.isGenuineKey(k)
	})
	// While the vault is locked it cannot know. Such a caller asks, reads and ends, and nothing is
	// granted before it is open and the key was looked at again, see sameKey.
	if err != nil && !errors.Is(err, errLocked) {
		return nobody, false
	}
	c := Caller{Role: vaultgen.RoleClient, ID: k.id, Name: k.name, entry: k.entry()}
	if k.kind == kindCoadmin {
		c.Role = vaultgen.RoleCoadmin
		if json.Unmarshal([]byte(k.rights), &c.Rights) != nil {
			return nobody, false
		}
	}
	if v.now().Sub(parseTS(k.used.String)) > time.Minute {
		_, _ = v.db.ExecContext(ctx, `UPDATE keys SET used_at = ? WHERE id = ?`, ts(v.now()), c.ID)
	}
	return c, true
}

type keyRow struct {
	id, kind, name, rights, created string
	hash, stamp                     []byte
	used                            sql.NullString
	foreign                         *bool // only in lists
}

func (k keyRow) fields() []string {
	return []string{k.id, k.kind, k.name, hex.EncodeToString(k.hash), k.rights}
}

func (k keyRow) entry() [32]byte { return [32]byte(macOf(nil, k.fields()...)) }

func (v *Vault) isGenuineKey(k keyRow) error { return v.genuine(k.stamp, "key", k.fields()...) }

func (v *Vault) keysIn(ctx context.Context, q querier, where string, args ...any) ([]keyRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, kind, name, hash, rights, created_at, used_at, stamp FROM keys WHERE `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []keyRow
	for rows.Next() {
		var k keyRow
		if err := rows.Scan(&k.id, &k.kind, &k.name, &k.hash, &k.rights, &k.created, &k.used, &k.stamp); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// anyKey finds one that was not taken away, whatever it says.
func (v *Vault) anyKey(ctx context.Context, q querier, kind, id string) (keyRow, error) {
	found, err := v.keysIn(ctx, q, `id = ? AND kind = ? AND removed_at IS NULL`, id, kind)
	if err == nil && len(found) == 0 {
		err = notFound("there is no such key")
	}
	if err != nil {
		return keyRow{}, err
	}
	return found[0], nil
}

// rightKey finds one that is as the vault wrote it. While the vault is locked nobody can say.
func (v *Vault) rightKey(ctx context.Context, q querier, kind, id string) (keyRow, error) {
	var k keyRow
	err := v.steady(func() (err error) {
		if k, err = v.anyKey(ctx, q, kind, id); err == nil {
			err = v.isGenuineKey(k)
		}
		return err
	})
	if errors.Is(err, errForeign) {
		return k, conflict("somebody changed the key of “%s” in the vault's file: take it away and let it in again", k.name)
	}
	if errors.Is(err, errLocked) {
		err = nil
	}
	return k, err
}

// sameKey looks again at the key with which somebody called, when something is about to be done with
// it. The call may have come in while the vault was locked and could not know, or before the key was
// changed or taken away.
func (v *Vault) sameKey(ctx context.Context, q querier, c Caller) error {
	kind := kindClient
	if c.Role == vaultgen.RoleCoadmin {
		kind = kindCoadmin
	}
	var k keyRow
	err := v.steady(func() (err error) {
		if k, err = v.anyKey(ctx, q, kind, c.ID); err == nil {
			err = v.isGenuineKey(k)
		}
		return err
	})
	switch {
	case errors.Is(err, errLocked):
		return err
	case err != nil:
		return denied("this key was taken away, or it is none that the vault made")
	case k.entry() != c.entry:
		return denied("this key was changed meanwhile: try again")
	}
	return nil
}

func (v *Vault) newKey(ctx context.Context, by Caller, kind, name, rights, action, format string, args ...any) (vaultgen.Done, error) {
	key := KeyPrefix + random(32)
	hash := sha256.Sum256([]byte(key))
	k := keyRow{id: newID("key"), kind: kind, name: name, hash: hash[:], rights: rights}
	return vaultgen.Done{Id: k.id, Key: &key}, v.tx(ctx, func(t *sql.Tx) error {
		stamp, err := v.stamp("key", k.fields()...)
		if err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO keys (id, kind, name, hash, rights, created_at, stamp) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			k.id, kind, name, k.hash, rights, ts(v.now()), stamp); err != nil {
			return err
		}
		return v.note(ctx, t, by, action, "", format, args...)
	})
}

// keyList are all keys of a kind, with a mark on those that are not as the vault wrote them.
func (v *Vault) keyList(ctx context.Context, kind string) (keys []keyRow, err error) {
	err = v.steady(func() (err error) {
		keys, err = v.keysIn(ctx, v.db, `kind = ? AND removed_at IS NULL`, kind)
		for i, k := range keys {
			keys[i].foreign = foreign(v.isGenuineKey(k))
		}
		return err
	})
	return keys, err
}

// foreign is a mark for a list, on an entry that is not as the vault wrote it.
func foreign(err error) *bool {
	if !errors.Is(err, errForeign) {
		return nil
	}
	yes := true
	return &yes
}

// removeKey takes a key away at once. It takes power away, so nothing has to be confirmed.
func (v *Vault) removeKey(ctx context.Context, c Caller, kind, id, action, what string) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	k, err := v.anyKey(ctx, v.db, kind, id)
	if err != nil {
		return vaultgen.Done{}, err
	}
	return vaultgen.Done{Id: id}, v.takeAway(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `UPDATE keys SET removed_at = ?, stamp = x'' WHERE id = ?`, ts(v.now()), id); err != nil {
			return err
		}
		v.mu.Lock()
		if v.key == nil {
			v.taken = append(v.taken, id)
		}
		v.mu.Unlock()
		return v.note(ctx, t, c, action, "", what, k.name)
	})
}

/* ---- co-admins ---- */

// grantedToday counts what a co-admin has granted in the last 24 hours.
func (v *Vault) grantedToday(ctx context.Context, key string) (int, error) {
	var n int
	err := v.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM accesses WHERE granted_by_key = ? AND created_at > ?`, key, ts(v.now().Add(-24*time.Hour))).Scan(&n)
	return n, err
}

// ListCoadmins lists the agents that may offer or grant.
func (v *Vault) ListCoadmins(ctx context.Context, c Caller) ([]vaultgen.Coadmin, error) {
	if err := onlyOwner(c); err != nil {
		return nil, err
	}
	keys, err := v.keyList(ctx, kindCoadmin)
	if err != nil {
		return nil, err
	}
	out := []vaultgen.Coadmin{}
	for _, k := range keys {
		one := vaultgen.Coadmin{Id: k.id, Name: k.name, CreatedAt: parseTS(k.created), UsedAt: timePtr(k.used), Foreign: k.foreign}
		if err := json.Unmarshal([]byte(k.rights), &one.Rights); err != nil {
			return nil, err
		}
		if one.GrantedToday, err = v.grantedToday(ctx, k.id); err != nil {
			return nil, err
		}
		one.May = v.inSentences(ctx, one.Rights)
		out = append(out, one)
	}
	return out, nil
}

// inSentences says what a co-admin may do.
func (v *Vault) inSentences(ctx context.Context, r vaultgen.CoadminRights) []string {
	details, err := v.checkRights(ctx, r)
	if err != nil {
		return []string{"What it was allowed is not there any more: " + err.Error()}
	}
	out := make([]string, len(details))
	for i, d := range details {
		out[i] = d.Text
	}
	return out
}

// barred is why a co-admin may not grant a request that waits, not even for an hour; nothing when it may.
func (v *Vault) barred(ctx context.Context, c Caller, r *requestRow) *string {
	if c.Role != vaultgen.RoleCoadmin || r.status != string(vaultgen.RequestWaiting) {
		return nil
	}
	v.granting.Lock()
	defer v.granting.Unlock()
	if err := v.mayGrant(ctx, c, r, 1); err != nil {
		why := err.Error()
		return &why
	}
	return nil
}

// checkRights checks what a co-admin is to be allowed, and says it in sentences.
func (v *Vault) checkRights(ctx context.Context, r vaultgen.CoadminRights) ([]vaultgen.Detail, error) {
	var out []vaultgen.Detail
	if r.Offer {
		out = append(out, vaultgen.Detail{Label: "Offer", Text: "It may write, change and remove packages, up to the ceiling of each service."})
	}
	if g := r.Grant; g != nil {
		if len(g.Clients) == 0 || len(g.Projects) == 0 || len(g.Services) == 0 {
			return nil, invalid("say for which AIPM servers, projects and services the co-admin may grant; * means all of them")
		}
		if g.MaxHours < 1 || g.PerDay < 1 {
			return nil, invalid("say for how many hours and how often a day the co-admin may grant")
		}
		projects, services, clients := "every project", "every service", "every AIPM server"
		if !slices.Contains(g.Clients, "*") {
			var names []string
			for _, id := range g.Clients {
				k, err := v.rightKey(ctx, v.db, kindClient, id)
				if err != nil {
					return nil, invalid("the AIPM server %q cannot be named: %v", id, err)
				}
				names = append(names, "“"+k.name+"”")
			}
			clients = "the AIPM server " + strings.Join(names, " or ")
		}
		if !slices.Contains(g.Projects, "*") {
			for _, p := range g.Projects {
				if !projectRe.MatchString(p) {
					return nil, invalid("%q is no project", p)
				}
			}
			projects = "the projects " + strings.Join(g.Projects, ", ")
		}
		if !slices.Contains(g.Services, "*") {
			var names []string
			for _, id := range g.Services {
				s, err := v.service(ctx, id)
				if err != nil {
					return nil, invalid("there is no service %q", id)
				}
				names = append(names, "“"+s.name+"”")
			}
			services = strings.Join(names, ", ")
		}
		out = append(out, vaultgen.Detail{Label: "Grant", Text: fmt.Sprintf("It may approve requests of %s on %s for %s, for %s at most, and %d a day.", projects, clients, services, span(g.MaxHours), g.PerDay)})
	}
	if r.AddServices {
		out = append(out, vaultgen.Detail{Label: "Add services", Text: "It may add a service with its admin login. Nothing can be offered there before you set a ceiling."})
	}
	if len(out) == 0 {
		return nil, invalid("a co-admin needs at least one right")
	}
	return out, nil
}

// AddCoadmin lets an agent in that may offer or grant without the owner.
func (v *Vault) AddCoadmin(ctx context.Context, c Caller, in vaultgen.CoadminWrite) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	name, err := title("the name of the co-admin", in.Name, 60)
	if err != nil {
		return vaultgen.Done{}, err
	}
	details, err := v.checkRights(ctx, in.Rights)
	if err != nil {
		return vaultgen.Done{}, err
	}
	rights, _ := json.Marshal(in.Rights)
	return v.perform(ctx, c, &operation{
		name: "AddCoadmin", summary: fmt.Sprintf("Let in the co-admin “%s”. It can then act here without you, within these limits.", name), details: details,
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			return v.newKey(ctx, by, kindCoadmin, name, string(rights), "coadmin.add", "Co-admin “%s” let in", name)
		},
	})
}

// ChangeCoadmin changes what a co-admin may do; its key stays.
func (v *Vault) ChangeCoadmin(ctx context.Context, c Caller, id string, in vaultgen.CoadminWrite) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	if _, err := v.rightKey(ctx, v.db, kindCoadmin, id); err != nil {
		return vaultgen.Done{}, err
	}
	name, err := title("the name of the co-admin", in.Name, 60)
	if err != nil {
		return vaultgen.Done{}, err
	}
	details, err := v.checkRights(ctx, in.Rights)
	if err != nil {
		return vaultgen.Done{}, err
	}
	rights, _ := json.Marshal(in.Rights)
	return v.perform(ctx, c, &operation{
		name: "ChangeCoadmin", summary: fmt.Sprintf("From now on the co-admin “%s” may do this without you.", name), details: details,
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			return vaultgen.Done{Id: id}, v.takeAway(ctx, func(t *sql.Tx) error {
				k, err := v.rightKey(ctx, t, kindCoadmin, id)
				if e := (*Error)(nil); errors.As(err, &e) && e.Status == 404 {
					err = conflict("the co-admin “%s” was taken away meanwhile", name)
				}
				if err != nil {
					return err
				}
				k.name, k.rights = name, string(rights)
				stamp, err := v.stamp("key", k.fields()...)
				if err != nil {
					return err
				}
				if _, err := t.ExecContext(ctx, `UPDATE keys SET name = ?, rights = ?, stamp = ? WHERE id = ?`, name, k.rights, stamp, id); err != nil {
					return err
				}
				return v.note(ctx, t, by, "coadmin.change", "", "The rights of the co-admin “%s” changed", name)
			})
		},
	})
}

// RemoveCoadmin takes the key of a co-admin away, and ends what it granted if that is wanted.
func (v *Vault) RemoveCoadmin(ctx context.Context, c Caller, id string, endAccesses bool) (vaultgen.Done, error) {
	// A grant that is under way is finished first, or it would not be among those that end.
	v.granting.Lock()
	done, err := v.removeKey(ctx, c, kindCoadmin, id, "coadmin.remove", "The key of the co-admin “%s” was taken away")
	v.granting.Unlock()
	if err == nil && endAccesses {
		_, err = v.EndAccesses(ctx, c, vaultgen.EndMany{Coadmin: &id})
	}
	return done, err
}

// limits are what a co-admin may grant now.
func (v *Vault) limits(ctx context.Context, by Caller) (*vaultgen.GrantRight, error) {
	if err := v.sameKey(ctx, v.db, by); err != nil {
		return nil, err
	}
	if by.Rights.Grant == nil {
		return nil, denied("this co-admin may not grant anything")
	}
	return by.Rights.Grant, nil
}

// itsBusiness says why a request is none that a co-admin with these limits answers at all.
func itsBusiness(g *vaultgen.GrantRight, r *requestRow) error {
	has := func(list []string, one string) bool { return slices.Contains(list, "*") || slices.Contains(list, one) }
	switch {
	case !has(g.Clients, r.clientID):
		return denied("this co-admin may not answer requests of the AIPM server “%s”", r.clientName)
	case !has(g.Projects, r.project):
		return denied("this co-admin may not answer requests of the project %s", r.project)
	case !has(g.Services, r.serviceID):
		return denied("this co-admin may not answer requests for this service")
	}
	return nil
}

// mayGrant says why a co-admin may not grant this, if it may not. v.granting is held.
func (v *Vault) mayGrant(ctx context.Context, by Caller, r *requestRow, hours int) error {
	g, err := v.limits(ctx, by)
	if err != nil {
		return err
	}
	if err := itsBusiness(g, r); err != nil {
		return err
	}
	if hours > g.MaxHours {
		return denied("this co-admin may grant %s at most", span(g.MaxHours))
	}
	n, err := v.grantedToday(ctx, by.ID)
	if err != nil {
		return err
	}
	if n >= g.PerDay {
		return denied("this co-admin may grant %d a day, and has done so", g.PerDay)
	}
	return nil
}

/* ---- AIPM servers ---- */

// ListClients lists the AIPM servers that may pass on requests.
func (v *Vault) ListClients(ctx context.Context, c Caller) ([]vaultgen.ClientInfo, error) {
	if err := onlyOwner(c); err != nil {
		return nil, err
	}
	keys, err := v.keyList(ctx, kindClient)
	if err != nil {
		return nil, err
	}
	out := []vaultgen.ClientInfo{}
	for _, k := range keys {
		out = append(out, vaultgen.ClientInfo{Id: k.id, Name: k.name, CreatedAt: parseTS(k.created), UsedAt: timePtr(k.used), Foreign: k.foreign})
	}
	return out, nil
}

// AddClient lets an AIPM server in.
func (v *Vault) AddClient(ctx context.Context, c Caller, in vaultgen.ClientAdd) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	name, err := title("the name of the AIPM server", in.Name, 60)
	if err != nil {
		return vaultgen.Done{}, err
	}
	return v.perform(ctx, c, &operation{
		name: "AddClient", summary: fmt.Sprintf("Let in the AIPM server “%s”. Its projects can then ask for access. It cannot approve anything.", name),
		run: func(ctx context.Context, by Caller) (vaultgen.Done, error) {
			return v.newKey(ctx, by, kindClient, name, "{}", "client.add", "AIPM server “%s” let in", name)
		},
	})
}

// RemoveClient takes the key of an AIPM server away.
func (v *Vault) RemoveClient(ctx context.Context, c Caller, id string, endAccesses bool) (vaultgen.Done, error) {
	v.granting.Lock() // as with a co-admin
	done, err := v.removeKey(ctx, c, kindClient, id, "client.remove", "The key of the AIPM server “%s” was taken away")
	v.granting.Unlock()
	if err != nil {
		return done, err
	}
	if _, err := v.db.ExecContext(ctx, `UPDATE requests SET status = 'declined', answered_at = ?, answered_by = ?, note = 'The AIPM server that asked was removed.' WHERE client_id = ? AND status = 'waiting'`,
		ts(v.now()), c.said(), id); err != nil {
		return done, err
	}
	if endAccesses {
		_, err = v.endWhere(ctx, c, `r.client_id = ?`, id)
	}
	return done, err
}

// span says a number of hours.
func span(hours int) string {
	switch {
	case hours == 1:
		return "1 hour"
	case hours >= 48 && hours%24 == 0:
		return fmt.Sprintf("%d hours (%d days)", hours, hours/24)
	}
	return fmt.Sprintf("%d hours", hours)
}
