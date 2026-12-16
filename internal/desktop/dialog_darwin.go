package desktop

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	"github.com/c0ze/armarium/internal/httpapi"
)

// folderScript shows the folder picker in front of other windows, opening in
// the folder given as its argument, if any.
const folderScript = `on run argv
	tell me to activate
	set msg to "Choose a folder for Armarium"
	if (count of argv) > 0 then
		return POSIX path of (choose folder with prompt msg default location (POSIX file (item 1 of argv)))
	end if
	return POSIX path of (choose folder with prompt msg)
end run`

// chooseFolder shows the macOS folder picker in front of other windows,
// opening in start when it is set.
func chooseFolder(ctx context.Context, start string) (string, error) {
	args := []string{"-e", folderScript}
	if start != "" {
		args = append(args, "--", start)
	}
	out, err := exec.CommandContext(ctx, "osascript", args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && strings.Contains(string(ee.Stderr), "-128") { // User canceled.
			return "", httpapi.ErrCancelled
		}
		return "", err
	}
	path := strings.TrimSpace(string(out))
	if len(path) > 1 {
		path = strings.TrimSuffix(path, "/")
	}
	return path, nil
}
