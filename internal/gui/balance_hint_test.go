package gui

import (
	"os"
	"strings"
	"testing"
)

// The Balance field's hint gives "%" as the share used, as magpie reads it
// (provider's TestBalancePercentExampleIsUsed): its example is
// credits.used / 70 %, never a share left such as
// (1 - credits.used / 70) %, in app.js's hint and in each language's words
// for it (zh, zh-TW, ja, de, ko), each value read on its own: the English key
// they share says it too.
func TestBalanceHintPercentIsUsed(t *testing.T) {
	app, err := os.ReadFile("assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if s := string(app); strings.Contains(s, "(1 - credits.") || !strings.Contains(s, "credits.used / 70 %") || !strings.Contains(s, `\"%\" after it shows the share used`) {
		t.Error(`app.js's hint doesn't give credits.used / 70 % and say "%" shows the share used`)
	}
	words, err := os.ReadFile("assets/i18n.js")
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	for _, line := range strings.Split(string(words), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `"Where the amount is in the reply`) {
			continue
		}
		// the value starts after the key's closing quote, the first not escaped
		end := 1
		for end < len(line) && (line[end] != '"' || line[end-1] == '\\') {
			end++
		}
		if !strings.HasPrefix(line[end:], `": "`) {
			t.Fatalf("not a key and its value: %.80s", line)
		}
		values = append(values, line[end+4:])
	}
	if len(values) != 5 {
		t.Fatalf("%d languages have the hint, want 5 (zh, zh-TW, ja, de, ko)", len(values))
	}
	for _, v := range values {
		if !strings.Contains(v, "credits.used / 70 %") || strings.Contains(v, "(1 - ") {
			t.Errorf("a language's hint doesn't give credits.used / 70 %%: %.120s", v)
		}
	}
}
