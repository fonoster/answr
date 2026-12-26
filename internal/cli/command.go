package cli

import (
	"os"
	"path/filepath"
	"strings"
)

// Command is answr as the person can type it, such as ./answr in the folder of a download.
func Command() string {
	dir, err := os.Getwd()
	if err != nil {
		dir = ""
	}
	return commandOf(os.Args[0], dir)
}

func commandOf(started, dir string) string {
	folder, name := filepath.Split(started)
	name, ext := strings.TrimSuffix(name, ".exe"), filepath.Ext(name)
	if name != "answr" || folder == "" || strings.Contains(folder, "go-build") {
		return "answr" // from the PATH, with go run, in a test, or in answr-fake, which has a folder of its own
	}
	if filepath.Clean(folder) == dir { // PowerShell gives the whole path of .\answr
		folder, ext = "."+string(filepath.Separator), ""
	}
	path := folder + "answr" + ext
	if strings.Contains(path, " ") {
		return `"` + path + `"`
	}
	return path
}
