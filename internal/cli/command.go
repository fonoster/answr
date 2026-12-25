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

// commandOf also takes the path of answr-fake, which is next to answr.
func commandOf(started, dir string) string {
	folder, name := filepath.Split(started)
	name, ext := strings.TrimSuffix(name, ".exe"), filepath.Ext(name)
	if name != "answr" && name != "answr-fake" || folder == "" || strings.Contains(folder, "go-build") {
		return "answr" // from the PATH, with go run, or in a test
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
