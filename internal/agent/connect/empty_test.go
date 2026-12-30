package connect

import (
	"strings"
	"testing"
)

func TestRemoveFromAnEmptyFile(t *testing.T) {
	for _, src := range []string{"", " \n"} {
		out, changed, err := RemovePluginEntry([]byte(src), OpencodeEntry)
		if err != nil || changed || string(out) != src {
			t.Errorf("%q: %q, changed %v, %v", src, out, changed, err)
		}
	}
}

func TestHooksThatAreNotAListAreLeftAlone(t *testing.T) {
	f, err := GeminiFile(newExe)
	if err != nil {
		t.Fatal(err)
	}
	src := `{"hooks": {"` + f.sorted()[0] + `": {"mine": true}}}`
	if out, _, err := f.Add([]byte(src)); err == nil || !strings.Contains(err.Error(), "is not a list") {
		t.Errorf("err = %v, out = %s", err, out)
	}
}
