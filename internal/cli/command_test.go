package cli

import (
	"path/filepath"
	"testing"
)

func TestCommandOf(t *testing.T) {
	path := filepath.FromSlash
	here := path("/home/ana/answr-linux-x64")
	for _, c := range []struct{ started, want string }{
		{"answr", "answr"},
		{"./answr", "./answr"},
		{"./answr-fake", "./answr"},
		{"answr-linux-x64/answr", "answr-linux-x64/answr"},
		{"/home/ana/answr-linux-x64/answr", "./answr"},
		{"/home/ana/answr-linux-x64/answr.exe", "./answr"},
		{"/opt/answr", "/opt/answr"},
		{"/my tools/answr.exe", `"/my tools/answr.exe"`},
		{"/tmp/go-build123/b001/exe/answr", "answr"},
		{"/tmp/cli.test", "answr"},
	} {
		if got := commandOf(path(c.started), here); got != path(c.want) {
			t.Errorf("%s: got %s, want %s", c.started, got, c.want)
		}
	}
}
