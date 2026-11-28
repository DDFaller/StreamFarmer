package kick

import "testing"

func TestBrowserCookieTokenNormalization(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"  123%7CfixtureSecret  ", "123|fixtureSecret"},
		{"123%7cfixtureSecret", "123|fixtureSecret"},
		{"123|fixture+Secret", "123|fixture+Secret"},
		{"123%7Cfixture%2BSecret", "123|fixture+Secret"},
	} {
		got, err := cleanToken(tc.input)
		if err != nil || got != tc.want {
			t.Fatalf("cookie normalization failed: %v", err)
		}
	}
	for _, input := range []string{"123%7Cbad%0Aheader", "123%7Cbad%00header", "123%zz", ""} {
		if _, err := cleanToken(input); err == nil {
			t.Fatal("invalid cookie accepted")
		}
	}
}
