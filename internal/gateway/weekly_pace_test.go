package gateway

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Use before expiry puts first the account with the most of its week left per
// hour until it renews — the one with the most to lose at its reset — not
// the one with the most left: 20% left and an hour to go beats 60% left
// and five days. One all but used up goes last; equal paces keep their
// order; one not known counts as a fresh week, a Claude one too; one with
// the five hours alone goes by what they have left per hour until they
// renew (#576); a key whose windows aren't known goes in its order.
//
// PIN (2026-10-01): weekly pace is its own option, "pace"; Least used
// keeps its most-left-first meaning and Smart is left as it is (yetone,
// PR #517 review).
//
// PIN (2026-10-20, owner): pace is the one rule, spent last. The 90%
// tier, learns-first, the 10% bands and the tokens tie-break the review
// added are gone (docs/261020-eval-WEEKLY_PACE_SIMPLIFY-routes_pace.md §6).
func TestWeeklyPace(t *testing.T) {
	old := allowances
	defer func() { allowances = old }()
	now := time.Now()
	share := map[string]provider.Allowance{}
	allowances = func(string) map[string]provider.Allowance { return share }
	p := provider.Provider{ID: "codex", Routing: provider.Pace, Account: &provider.Account{Agent: "codex", User: "a@x.com"}}
	acct := func(user string) candidate {
		return candidate{p: provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: user}}, model: "gpt-5.6-sol", rest: "codex#" + user}
	}
	week := func(used float64, in time.Duration) provider.Allowance {
		return provider.Allowance{
			{Used: 10, Resets: now.Add(time.Hour), Span: 5 * time.Hour},
			{Used: used, Resets: now.Add(in), Span: 7 * 24 * time.Hour},
		}
	}
	order := func(cs ...candidate) string {
		got, _ := weigh(p, cs, "gpt-5.6-sol", provider.Chat)
		var s []string
		for _, c := range got {
			s = append(s, c.p.Account.User[:1])
		}
		return strings.Join(s, "")
	}

	// the owner's case: 80% used renewing in an hour has the most to lose
	share["a@x.com"] = week(40, 5*24*time.Hour) // 60 left / 120 h = 0.5
	share["b@x.com"] = week(80, time.Hour)      // 20 left in 1 h; its five hours let 90 / 7 ≈ 12.9 through
	if got := order(acct("a@x.com"), acct("b@x.com")); got != "ba" {
		t.Fatalf("imminent renewal first: %s", got)
	}
	// renewing the same hour, pace is most left first
	share["a@x.com"] = week(30, 76*time.Hour)
	share["b@x.com"] = week(70, 76*time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("same deadline, most left first: %s", got)
	}
	// a pace within a tenth of the other's is still behind it: no band
	share["a@x.com"] = week(50, 76*time.Hour)
	share["b@x.com"] = week(54, 76*time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("the higher pace first, however close: %s", got)
	}
	// the same pace exactly: their order
	share["b@x.com"] = week(50, 76*time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ba" {
		t.Fatalf("equal paces keep their order: %s", got)
	}
	// all but used up: last, though its pace is the highest
	share["a@x.com"] = week(40, 5*24*time.Hour)
	share["b@x.com"] = week(98, time.Hour) // 2 left / 1 h = 2 > 0.5
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("spent last: %s", got)
	}
	// its five hours at 95%, its week healthy and renewing soon: by its
	// week's pace, ahead of the fresh account — not spent, it is not held
	// back (a 429 from the five hours rests it)
	share["a@x.com"] = provider.Allowance{
		{Used: 95, Resets: now.Add(time.Hour), Span: 5 * time.Hour},
		{Used: 10, Resets: now.Add(2 * time.Hour), Span: 7 * 24 * time.Hour},
	}
	share["b@x.com"] = week(0, 7*24*time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("five hours running low still go by pace: %s", got)
	}
	// running low by its pace among the rest — first here, its week
	// renewing in two hours (90 / 2 h against a's 60 / 120 h) — and ahead
	// of one spent
	share["c@x.com"] = provider.Allowance{{Used: 92, Resets: now.Add(time.Hour), Span: 5 * time.Hour}, {Used: 10, Resets: now.Add(2 * time.Hour), Span: 7 * 24 * time.Hour}}
	share["a@x.com"] = week(40, 5*24*time.Hour)
	share["b@x.com"] = week(99, time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com"), acct("c@x.com")); got != "cab" {
		t.Fatalf("running low by pace, then the spent: %s", got)
	}
	delete(share, "c@x.com")
	// Opus's own week decides an Opus request; Sonnet's goes by the general
	share["a@x.com"] = provider.Allowance{
		{Used: 10, Resets: now.Add(2 * 24 * time.Hour), Span: 7 * 24 * time.Hour},
		{Used: 95, Resets: now.Add(2 * 24 * time.Hour), Span: 7 * 24 * time.Hour, Model: "opus"},
	}
	share["b@x.com"] = provider.Allowance{
		{Used: 60, Resets: now.Add(2 * 24 * time.Hour), Span: 7 * 24 * time.Hour},
		{Used: 60, Resets: now.Add(2 * 24 * time.Hour), Span: 7 * 24 * time.Hour, Model: "opus"},
	}
	opus := func(user string) candidate {
		c := acct(user)
		c.model = "claude-opus-5-5"
		return c
	}
	if got, _ := weigh(p, []candidate{opus("a@x.com"), opus("b@x.com")}, "claude-opus-5-5", provider.Anthropic); got[0].p.Account.User != "b@x.com" {
		t.Fatalf("Opus request goes by the Opus week: %s first", got[0].p.Account.User)
	}
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("a Sonnet request goes by the general week: %s", got)
	}
	// one not known counts as a fresh week once it has answered lately
	// (a Codex account not known is asked first before, its reply to tell
	// its week: TestUnknownCodexAccountIsAsked): ahead of one half
	// through its, behind one about to lose what it has
	delete(share, "c@x.com")
	freshAnswered(t)
	noteCodexAnswered("codex", "c@x.com", now)
	share["a@x.com"] = week(40, 5*24*time.Hour)
	share["b@x.com"] = week(80, time.Hour)
	if got := order(acct("a@x.com"), acct("c@x.com"), acct("b@x.com")); got != "bca" {
		t.Fatalf("not known as a fresh week: %s", got)
	}
	// one not known that tells what it has left as it answers (a Claude
	// account) is a fresh week too: no first place to learn it
	claude := func(user string) candidate {
		c := acct(user)
		c.p.Account.Agent, c.rest = "claude", "claude#"+user
		return c
	}
	cl := func(cs ...candidate) string {
		got, _ := weigh(p, cs, "gpt-5.6-sol", provider.Chat)
		var s []string
		for _, c := range got {
			s = append(s, c.p.Account.User[:1])
		}
		return strings.Join(s, "")
	}
	if got := cl(claude("a@x.com"), claude("c@x.com"), claude("b@x.com")); got != "bca" {
		t.Fatalf("one that learns goes by a fresh week: %s", got)
	}
	// ...and by its pace once its answer has told
	share["c@x.com"] = week(50, 5*24*time.Hour) // 0.42, behind a's 0.5
	if got := cl(claude("c@x.com"), claude("a@x.com"), claude("b@x.com")); got != "bac" {
		t.Fatalf("known, it goes by its pace: %s", got)
	}
	delete(share, "c@x.com")
	// just under all but used up, it goes by its pace: its five hours'
	// 2.1% left, a seventh of the week each, over the hour (0.3), ahead of
	// b's week (20 / 120 h, 0.17)
	share["a@x.com"] = provider.Allowance{{Used: 97.9, Resets: now.Add(time.Hour), Span: 5 * time.Hour}, {Used: 10, Resets: now.Add(time.Hour), Span: 7 * 24 * time.Hour}}
	share["b@x.com"] = week(80, 5*24*time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("97.9%% is not spent: %s", got)
	}
	// its five hours all but used up, its week healthy: last all the same,
	// though its pace (0.29) is still b's (0.17) and more
	share["a@x.com"] = provider.Allowance{
		{Used: 98, Resets: now.Add(time.Hour), Span: 5 * time.Hour},
		{Used: 10, Resets: now.Add(time.Hour), Span: 7 * 24 * time.Hour},
	}
	share["b@x.com"] = week(80, 5*24*time.Hour)
	if got := order(acct("a@x.com"), acct("b@x.com")); got != "ba" {
		t.Fatalf("five hours spent: %s", got)
	}
	// both spent: by their pace, as the rest — a, at 100% of its five
	// hours, has none left to spend before they renew (0), b at 98% has
	// 2% of them (0.29)
	share["b@x.com"] = provider.Allowance{{Used: 98, Resets: now.Add(time.Hour), Span: 5 * time.Hour}, {Used: 50, Resets: now.Add(time.Hour), Span: 7 * 24 * time.Hour}}
	share["a@x.com"][0].Used = 100
	if got := order(acct("a@x.com"), acct("b@x.com")); got != "ba" {
		t.Fatalf("the spent by their pace: %s", got)
	}
	// ...by pace, not by the share used: a week at 99% renewing in the hour
	// (1 / 1 h) goes before one at 98% renewing in twenty (2 / 20 h)
	share["a@x.com"] = week(99, time.Hour)
	share["b@x.com"] = week(98, 20*time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("the spent by pace, not by what they used: %s", got)
	}
	// the account has the five hours alone (Claude Enterprise): what they
	// have left is lost within the hour, so it goes by that per hour,
	// ahead of the one not known (a fresh week) (#576)
	share["a@x.com"] = provider.Allowance{{Used: 80, Resets: now.Add(time.Hour), Span: 5 * time.Hour}} // 20 / 1 h
	share["b@x.com"] = provider.Allowance{{Used: 5, Resets: now.Add(time.Hour), Span: 5 * time.Hour}}  // 95 / 1 h
	share["c@x.com"] = provider.Allowance{{Used: 0, Resets: now.Add(time.Hour), Span: 5 * time.Hour}}  // 100 / 1 h
	delete(share, "d@x.com")
	noteCodexAnswered("codex", "d@x.com", now) // answered lately: a fresh week, not asked first
	if got := order(acct("a@x.com"), acct("d@x.com"), acct("c@x.com"), acct("b@x.com")); got != "cbad" {
		t.Fatalf("five hours alone go by what they lose at their reset: %s", got)
	}
	// five hours alone, not started, against a week with 80% left and
	// five days to go: the five hours first (100 / 5 h beats 80 / 120 h);
	// a week with 40% left renewing in an hour beats them (40 / 1 h)
	share["a@x.com"] = provider.Allowance{{Used: 0, Span: 5 * time.Hour}}
	share["b@x.com"] = week(20, 5*24*time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("five hours alone ahead of a far week: %s", got)
	}
	share["b@x.com"] = provider.Allowance{{Used: 60, Resets: now.Add(time.Hour), Span: 7 * 24 * time.Hour}}
	if got := order(acct("a@x.com"), acct("b@x.com")); got != "ba" {
		t.Fatalf("a week renewing sooner with more to lose first: %s", got)
	}
	// with five hours beside that week, only what they have left can be
	// spent before it renews: 90 of them, a seventh of the week each, is
	// 12.9 an hour, behind the five hours alone (xianhongtao on Discord)
	share["b@x.com"] = week(60, time.Hour)
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("a week capped by its five hours: %s", got)
	}
	// three paces a twelfth apart go by their pace alone, from either
	// listing: what magpie sent them lately decides nothing
	share["a@x.com"] = week(0, 100*time.Hour)  // 1.00
	share["b@x.com"] = week(9, 100*time.Hour)  // 0.91
	share["c@x.com"] = week(17, 100*time.Hour) // 0.83
	sent := func(c candidate, n float64) {
		routed.Lock()
		defer routed.Unlock()
		if _, had := routed.used[c.restKey()]; !had {
			t.Cleanup(func() { routed.Lock(); delete(routed.used, c.restKey()); routed.Unlock() })
		}
		routed.used[c.restKey()] = tokenUse{n, now}
	}
	sent(acct("a@x.com"), 3000)
	sent(acct("b@x.com"), 2000)
	sent(acct("c@x.com"), 1000)
	if got := order(acct("a@x.com"), acct("b@x.com"), acct("c@x.com")); got != "abc" {
		t.Fatalf("by pace, not tokens: %s", got)
	}
	if got := order(acct("c@x.com"), acct("b@x.com"), acct("a@x.com")); got != "abc" {
		t.Fatalf("the same from the other end: %s", got)
	}
	// keys whose windows aren't known have no pace: their order, whatever
	// was sent to them lately
	key := func(id string) candidate {
		return candidate{p: provider.Provider{ID: id, Key: "k"}, model: "gpt-5.6-sol", rest: id}
	}
	sent(key("k1"), 500)
	sent(key("k2"), 100)
	kp := provider.Provider{ID: "keys", Routing: provider.Pace}
	if got, _ := weigh(kp, []candidate{key("k1"), key("k2")}, "gpt-5.6-sol", provider.Chat); got[0].p.ID != "k1" {
		t.Fatalf("keys in their order: %s first", got[0].p.ID)
	}
	if got, _ := weigh(kp, []candidate{key("k2"), key("k1")}, "gpt-5.6-sol", provider.Chat); got[0].p.ID != "k2" {
		t.Fatalf("keys in their order, the other way: %s first", got[0].p.ID)
	}
	// a key follows the subscriptions with a week
	if got, _ := weigh(p, []candidate{key("k2"), acct("a@x.com")}, "gpt-5.6-sol", provider.Chat); got[0].p.Account == nil {
		t.Fatal("a key before a subscription")
	}
	// the trace tells the pace and the window it went by, the week's
	// (20 / 2 h, under what its five hours let through: 90 / 7 / 1 h)
	share["a@x.com"] = week(40, 5*24*time.Hour)
	share["b@x.com"] = week(80, 2*time.Hour)
	got, wg := weigh(p, []candidate{acct("a@x.com"), acct("b@x.com")}, "gpt-5.6-sol", provider.Chat)
	if w := weighed(got[0], p, wg, false, provider.Chat); w.Pace < 9.5 || w.Pace > 10.5 || w.Due == nil || !w.Due.Equal(share["b@x.com"][1].Resets) || w.DueBy != "" {
		t.Fatalf("the trace: pace %v due %v", w.Pace, w.Due)
	}
	// Least used keeps its meaning: the most left first, whatever renews when
	p.Routing = provider.LeastUsed
	if got := order(acct("b@x.com"), acct("a@x.com")); got != "ab" {
		t.Fatalf("least used is most left first: %s", got)
	}
}

// Eleven ChatGPT accounts under Use before expiry (and Smart), one of them
// not known — its usage reading fails, or named no window: it was a whole
// fresh week (provider.FreshPace) under Use before expiry and after every
// account known under Smart, so with ten others with room it was never
// sent a request, and never known (peterpark8527 on Discord: "有个账号始终
// 没有被调用"). It goes first while it hasn't answered lately, as a Claude
// account not known does, for its reply to tell its week
// (provider.NoteCodexLimits); once it answered, it goes where its pace,
// as not known, puts it, until it is known or an hour has gone by.
func TestUnknownCodexAccountIsAsked(t *testing.T) {
	old := allowances
	defer func() { allowances = old }()
	freshAnswered(t)
	now := time.Now()
	share := map[string]provider.Allowance{}
	allowances = func(string) map[string]provider.Allowance { return share }
	var cs []candidate
	for i := range 11 {
		user := fmt.Sprintf("u%02d@x.com", i)
		cs = append(cs, candidate{p: provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: user}}, model: "gpt-5.6-sol", rest: "codex#" + user})
		if i == 7 {
			continue // its reading never came back
		}
		share[user] = provider.Allowance{
			{Used: 5, Resets: now.Add(3 * time.Hour), Span: 5 * time.Hour},
			{Used: float64(10 + 5*i), Resets: now.Add(time.Duration(30+10*i) * time.Hour), Span: 7 * 24 * time.Hour},
		}
	}
	// own: pace has no learns-first (PIN 2026-10-20, owner): the account
	// not known goes where a fresh week's pace puts it, behind those with
	// more per hour to lose, ahead of those with less
	pace := provider.Provider{ID: "codex", Routing: provider.Pace}
	got, _ := weigh(pace, slices.Clone(cs), "gpt-5.6-sol", provider.Chat)
	var users []string
	for _, c := range got {
		users = append(users, c.p.Account.User)
	}
	if at := slices.Index(users, "u07@x.com"); at <= 0 || at == len(users)-1 {
		t.Fatalf("pace: the account not known at %d of %v, want by a fresh week's pace", at, users)
	}
	smart := provider.Provider{ID: "codex"}
	if got, _ := weigh(smart, slices.Clone(cs), "gpt-5.6-sol", provider.Chat); got[0].p.Account.User != "u07@x.com" {
		t.Fatalf("smart: %s first, the account not known is never asked", got[0].p.Account.User)
	}
	noteCodexAnswered("codex", "u07@x.com", now)
	if got, _ := weigh(smart, slices.Clone(cs), "gpt-5.6-sol", provider.Chat); got[0].p.Account.User == "u07@x.com" {
		t.Fatalf("smart: answered a moment ago and still first")
	}
	noteCodexAnswered("codex", "u07@x.com", now.Add(-codexLearnAgain-time.Minute))
	if got, _ := weigh(smart, slices.Clone(cs), "gpt-5.6-sol", provider.Chat); got[0].p.Account.User != "u07@x.com" {
		t.Fatalf("smart: an hour on, not known still, it isn't asked again: %s", got[0].p.Account.User)
	}
	// none known (every reading held, or not back yet): the order stands,
	// no week started before it is needed
	for k := range share {
		delete(share, k)
	}
	noteCodexAnswered("codex", "u00@x.com", now) // not to be asked behind the rest
	for _, routing := range []string{provider.Pace, ""} {
		p := provider.Provider{ID: "codex", Routing: routing}
		got, _ := weigh(p, slices.Clone(cs), "gpt-5.6-sol", provider.Chat)
		if u := got[0].p.Account.User; u != "u00@x.com" {
			t.Fatalf("routing %q, none known: %s first, not the first listed", routing, u)
		}
	}
}

// freshAnswered has no Codex account answered lately, until t ends.
func freshAnswered(t *testing.T) {
	t.Helper()
	codexAnswered.Lock()
	was := codexAnswered.m
	codexAnswered.m = map[string]time.Time{}
	codexAnswered.Unlock()
	t.Cleanup(func() {
		codexAnswered.Lock()
		codexAnswered.m = was
		codexAnswered.Unlock()
	})
}
