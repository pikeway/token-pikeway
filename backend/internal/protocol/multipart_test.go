package protocol

import "testing"

// TestAmbiguousMultipartName rejects only names that parsers can read differently.
func TestAmbiguousMultipartName(t *testing.T) {
	for value, want := range map[string]bool{
		`form-data; name="model"`:                                             false,
		`form-data; name="model"; name*=UTF-8''prompt`:                        true,
		`form-data; name="model";NAME*0="pro"; name*1="mpt"`:                  true,
		`form-data; name="image"; filename="a.png"; filename*=UTF-8''%E5.png`: false,
		`form-data; name="image"; filename="x; name* notes.png"`:              false,
		`form-data; name="image"; filename="x\"; name* notes.png"`:            false,
		`form-data; name="image"; filename="x; name* n.png"; name*=UTF-8''m`:  true,
		`form-data; name`: false,
	} {
		if got := AmbiguousMultipartName([]string{value}); got != want {
			t.Errorf("%s: got %v, want %v", value, got, want)
		}
	}
	if !AmbiguousMultipartName([]string{`form-data; name="a"`, `form-data; name="model"`}) {
		t.Error("two Content-Disposition headers must be ambiguous")
	}
}
