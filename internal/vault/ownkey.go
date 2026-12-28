package vault

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"time"

	"github.com/7c/aipm/internal/api/vaultgen"
	"github.com/7c/aipm/internal/vault/driver"
)

// At some services nobody types an admin login in: the vault has a key of its own there, another
// one for each address. It is made from the data key whenever it is needed and written down nowhere,
// so whoever adds the same service again finds it let in.

// serviceSeed is the secret from which a driver makes the vault's key for one service.
func (v *Vault) serviceSeed(kind, address string) ([]byte, error) {
	key, err := v.dataKey()
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return macOf(macOf(key, "aipm vault keys for services"), kind, address), nil
}

func hasOwnKey(d driver.Driver) bool {
	_, letIn := d.Key(make([]byte, sha256.Size))
	return letIn != ""
}

// ServiceKey says what lets the vault in at a service.
func (v *Vault) ServiceKey(c Caller, kind, address string) (vaultgen.ServiceKey, error) {
	none := vaultgen.ServiceKey{}
	if ownerOrCoadmin(c) != nil || !c.owner() && !c.Rights.AddServices {
		return none, denied("only who may add services needs the vault's key for one")
	}
	d, err := v.driver(kind)
	if err != nil {
		return none, err
	}
	if !hasOwnKey(d) {
		return none, notFound("the vault has no key of its own for this kind of service: it takes an admin login")
	}
	if address, err = d.Address(address); err != nil {
		return none, invalid("%v", err)
	}
	seed, err := v.serviceSeed(kind, address)
	if err != nil {
		return none, err
	}
	defer clear(seed)
	_, letIn := d.Key(seed)
	return vaultgen.ServiceKey{Address: address, LetIn: letIn}, nil
}

// keyed gives a driver the vault's own key, where it wants one, each time it is needed.
type keyed struct {
	driver.Driver
	v *Vault
}

func (k keyed) with(t driver.Target) (driver.Target, error) {
	if !hasOwnKey(k.Driver) {
		return t, nil
	}
	seed, err := k.v.serviceSeed(k.Kind(), t.Address)
	if err != nil {
		return t, err
	}
	defer clear(seed)
	login, _ := k.Key(seed)
	maps.Copy(login, t.Login) // and never into the login that the vault keeps
	t.Login = login
	return t, nil
}

func (k keyed) Check(ctx context.Context, t driver.Target) error {
	t, err := k.with(t)
	if err != nil {
		return err
	}
	return k.Driver.Check(ctx, t)
}

func (k keyed) Create(ctx context.Context, t driver.Target, account string, rights driver.Values, until time.Time) (driver.Values, error) {
	t, err := k.with(t)
	if err != nil {
		return nil, err
	}
	return k.Driver.Create(ctx, t, account, rights, until)
}

func (k keyed) End(ctx context.Context, t driver.Target, account string, rights driver.Values) error {
	t, err := k.with(t)
	if err != nil {
		return err
	}
	return k.Driver.End(ctx, t, account, rights)
}

func (k keyed) List(ctx context.Context, t driver.Target) ([]driver.Account, error) {
	t, err := k.with(t)
	if err != nil {
		return nil, err
	}
	return k.Driver.List(ctx, t)
}

// Others and Restore are for kinds of services whose accounts can pass on what they may do.
func (k keyed) Others(ctx context.Context, t driver.Target, rights driver.Values) ([]driver.Right, error) {
	shares, ok := k.Driver.(driver.Shares)
	if !ok {
		return nil, nil
	}
	t, err := k.with(t)
	if err != nil {
		return nil, err
	}
	return shares.Others(ctx, t, rights)
}

func (k keyed) Restore(ctx context.Context, t driver.Target, given map[string]driver.Values) (map[string]string, error) {
	shares, ok := k.Driver.(driver.Shares)
	if !ok {
		return nil, nil
	}
	t, err := k.with(t)
	if err != nil {
		return nil, err
	}
	return shares.Restore(ctx, t, given)
}

// macOf is a MAC over parts, each with its length, so that nothing moves from one into the next.
func macOf(key []byte, parts ...string) []byte {
	h := sha256.New()
	for _, p := range parts {
		_ = binary.Write(h, binary.BigEndian, uint64(len(p)))
		h.Write([]byte(p))
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(h.Sum(nil))
	return mac.Sum(nil)
}
