package vault

import (
	"context"
	"crypto/sha256"
	"database/sql"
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
	if !strings.HasPrefix(key, KeyPrefix) {
		return Caller{Role: vaultgen.RoleNone}, false
	}
	hash := sha256.Sum256([]byte(key))
	var c Caller
	var kind, rights string
	var used sql.NullString
	err := v.db.QueryRowContext(ctx, `SELECT id, kind, name, rights, used_at FROM keys WHERE hash = ? AND removed_at IS NULL`, hash[:]).Scan(&c.ID, &kind, &c.Name, &rights, &used)
	if err != nil {
		return Caller{Role: vaultgen.RoleNone}, false
	}
	c.Role = vaultgen.RoleClient
	if kind == kindCoadmin {
		c.Role = vaultgen.RoleCoadmin
		if json.Unmarshal([]byte(rights), &c.Rights) != nil {
			return Caller{Role: vaultgen.RoleNone}, false
		}
	}
	if v.now().Sub(parseTS(used.String)) > time.Minute {
		_, _ = v.db.ExecContext(ctx, `UPDATE keys SET used_at = ? WHERE id = ?`, ts(v.now()), c.ID)
	}
	return c, true
}

func (v *Vault) newKey(ctx context.Context, by Caller, kind, name, rights, action, format string, args ...any) (vaultgen.Done, error) {
	key := KeyPrefix + random(32)
	hash := sha256.Sum256([]byte(key))
	done := vaultgen.Done{Id: newID("key"), Key: &key}
	return done, v.tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `INSERT INTO keys (id, kind, name, hash, rights, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			done.Id, kind, name, hash[:], rights, ts(v.now())); err != nil {
			return err
		}
		return v.note(ctx, t, by, action, "", format, args...)
	})
}

type keyRow struct {
	id, name, rights, created string
	used                      sql.NullString
}

func (v *Vault) keysOf(ctx context.Context, kind string) ([]keyRow, error) {
	rows, err := v.db.QueryContext(ctx, `SELECT id, name, rights, created_at, used_at FROM keys WHERE kind = ? AND removed_at IS NULL ORDER BY created_at, id`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []keyRow
	for rows.Next() {
		var k keyRow
		if err := rows.Scan(&k.id, &k.name, &k.rights, &k.created, &k.used); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (v *Vault) keyName(ctx context.Context, kind, id string) (string, error) {
	var name string
	err := v.db.QueryRowContext(ctx, `SELECT name FROM keys WHERE id = ? AND kind = ? AND removed_at IS NULL`, id, kind).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", notFound("there is no such key")
	}
	return name, err
}

// removeKey takes a key away at once. It takes power away, so nothing has to be confirmed.
func (v *Vault) removeKey(ctx context.Context, c Caller, kind, id, action, what string) (vaultgen.Done, error) {
	if err := onlyOwner(c); err != nil {
		return vaultgen.Done{}, err
	}
	name, err := v.keyName(ctx, kind, id)
	if err != nil {
		return vaultgen.Done{}, err
	}
	return vaultgen.Done{Id: id}, v.tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `UPDATE keys SET removed_at = ? WHERE id = ?`, ts(v.now()), id); err != nil {
			return err
		}
		return v.note(ctx, t, c, action, "", what, name)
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
	keys, err := v.keysOf(ctx, kindCoadmin)
	if err != nil {
		return nil, err
	}
	out := []vaultgen.Coadmin{}
	for _, k := range keys {
		one := vaultgen.Coadmin{Id: k.id, Name: k.name, CreatedAt: parseTS(k.created), UsedAt: timePtr(k.used)}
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
		if len(g.Projects) == 0 || len(g.Services) == 0 {
			return nil, invalid("say for which projects and services the co-admin may grant; * means all of them")
		}
		if g.MaxHours < 1 || g.PerDay < 1 {
			return nil, invalid("say for how many hours and how often a day the co-admin may grant")
		}
		projects, services := "every project", "every service"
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
				names = append(names, s.name)
			}
			services = strings.Join(names, ", ")
		}
		out = append(out, vaultgen.Detail{Label: "Grant", Text: fmt.Sprintf("It may approve requests of %s for %s, for %s at most, and %d a day.", projects, services, span(g.MaxHours), g.PerDay)})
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
	if _, err := v.keyName(ctx, kindCoadmin, id); err != nil {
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
			return vaultgen.Done{Id: id}, v.tx(ctx, func(t *sql.Tx) error {
				res, err := t.ExecContext(ctx, `UPDATE keys SET name = ?, rights = ? WHERE id = ? AND removed_at IS NULL`, name, string(rights), id)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					return conflict("the key of this co-admin was taken away meanwhile")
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

// mayGrant says why a co-admin may not grant this, if it may not. v.granting is held.
func (v *Vault) mayGrant(ctx context.Context, by Caller, r *requestRow, hours int) error {
	// What it may do is read again: it may have changed since the call came in.
	var raw string
	if err := v.db.QueryRowContext(ctx, `SELECT rights FROM keys WHERE id = ? AND kind = ? AND removed_at IS NULL`, by.ID, kindCoadmin).Scan(&raw); err != nil {
		return denied("the key of this co-admin was taken away")
	}
	var rights vaultgen.CoadminRights
	if err := json.Unmarshal([]byte(raw), &rights); err != nil {
		return err
	}
	g := rights.Grant
	switch {
	case g == nil:
		return denied("this co-admin may not grant anything")
	case !slices.Contains(g.Projects, "*") && !slices.Contains(g.Projects, r.project):
		return denied("this co-admin may not grant anything to the project %s", r.project)
	case !slices.Contains(g.Services, "*") && !slices.Contains(g.Services, r.serviceID):
		return denied("this co-admin may not grant anything on this service")
	case hours > g.MaxHours:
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
	keys, err := v.keysOf(ctx, kindClient)
	if err != nil {
		return nil, err
	}
	out := []vaultgen.ClientInfo{}
	for _, k := range keys {
		out = append(out, vaultgen.ClientInfo{Id: k.id, Name: k.name, CreatedAt: parseTS(k.created), UsedAt: timePtr(k.used)})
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
	done, err := v.removeKey(ctx, c, kindClient, id, "client.remove", "The key of the AIPM server “%s” was taken away")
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
