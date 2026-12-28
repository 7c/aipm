package vault

import (
	"sync"
	"testing"
	"time"
)

// Whoever reaches the vault may ask for a challenge and try a passphrase. That must not keep the
// owner from doing the same.

func TestAskingForManyChallengesKeepsNobodyOut(t *testing.T) {
	s := newShop(t)
	mine, err := s.v.StartSignIn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 5000 {
		if _, err := s.v.StartSignIn(ctx); err != nil {
			t.Fatalf("a challenge is refused: %v", err)
		}
	}
	if len(s.v.challenges) != 0 {
		t.Errorf("the vault remembers %d challenges of nobody", len(s.v.challenges))
	}
	if _, err := s.v.SignIn(ctx, s.key.Sign(mine)); err != nil {
		t.Errorf("the owner signs in: %v", err)
	}
	r := s.ask(1)
	s.confirmed(s.v.Approve(ctx, s.owner, r.Id, approveAll))

	for range mostChallenges { // those of a signed-in browser it does remember, but not without end
		if _, err := s.v.StartPasskey(s.owner); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.v.StartPasskey(s.owner)
	refused(t, "one more", err, 429, "a few minutes")
	s.clock.advance(challengeStays + time.Second)
	if _, err := s.v.StartPasskey(s.owner); err != nil {
		t.Errorf("a few minutes later: %v", err)
	}
}

func TestAChallengeForSigningInIsGoodOnceAndForAWhile(t *testing.T) {
	s := newShop(t)
	c, _ := s.v.StartSignIn(ctx)
	answer := s.key.Sign(c)
	if _, err := s.v.SignIn(ctx, answer); err != nil {
		t.Fatal(err)
	}
	_, err := s.v.SignIn(ctx, answer)
	refused(t, "the same answer again", err, 403, "used")
	c, _ = s.v.StartSignIn(ctx)
	s.clock.advance(challengeStays + time.Second)
	_, err = s.v.SignIn(ctx, s.key.Sign(c))
	refused(t, "an old one", err, 403, "too long")
	c, _ = s.v.StartSignIn(ctx)
	other, _ := s.v.StartSignIn(ctx)
	c.Id = other.Id
	_, err = s.v.SignIn(ctx, s.key.Sign(c))
	refused(t, "the number of another one", err, 403, "")
	for _, id := range []string{"", "chl", "chl_x_y", "chl_00_99999999999999999999", "chl_00_4102444800"} {
		c.Id = id
		_, err = s.v.SignIn(ctx, s.key.Sign(c))
		refused(t, "a made-up one "+id, err, 403, "")
	}
}

func TestWrongPassphrasesOfOthersDoNotKeepTheOwnerOut(t *testing.T) {
	s := newShop(t)
	if err := s.v.Lock(ctx, s.owner); err != nil {
		t.Fatal(err)
	}
	refused(t, "a wrong one", s.v.Unlock(ctx, Caller{}, "a wrong passphrase"), 403, "not the passphrase")
	refused(t, "the next one, too soon", s.v.Unlock(ctx, Caller{}, phrase), 429, "wait")
	c, _ := s.v.StartSignIn(ctx)
	token, err := s.v.SignIn(ctx, s.key.Sign(c))
	if err != nil {
		t.Fatalf("signing in works while it is locked: %v", err)
	}
	if err := s.v.Unlock(ctx, s.v.Browser(token), phrase); err != nil {
		t.Errorf("the owner, signed in with the passkey: %v", err)
	}
}

// Trying a passphrase takes much memory on purpose, so only one is tried at a time.
func TestPassphrasesAreTriedOneAfterTheOther(t *testing.T) {
	s := newShop(t)
	s.v.trying.Lock()
	refused(t, "while another one is tried", s.v.Unlock(ctx, Caller{}, phrase), 429, "wait")
	s.v.trying.Unlock()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.v.Unlock(ctx, s.owner, phrase); err != nil {
				t.Errorf("the owner waits for its turn: %v", err)
			}
		}()
	}
	wg.Wait()
}

func TestAnOutsiderDoesNotKeepTheOwnerFromSettingUp(t *testing.T) {
	f := fresh(t)
	for range 50 {
		_, err := f.v.SetUp(ctx, "wrong", phrase)
		refused(t, "a wrong code", err, 403, "code")
	}
	if _, err := f.v.SetUp(ctx, f.v.SetupCode(), phrase); err != nil {
		t.Errorf("the right code: %v", err)
	}
}
