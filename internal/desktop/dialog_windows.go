package desktop

import (
	"context"
	"os/exec"
	"strings"

	"github.com/c0ze/armarium/internal/httpapi"
)

// The folder dialog runs in PowerShell. The owner clicks "Choose folder…" in
// the browser, so the browser owns the foreground, and Windows doesn't let
// this PowerShell (a child of the tray app) take it: a dialog owned by a
// hidden form opens behind the browser. So the script shows an invisible
// owner form and brings it to the front by attaching to the foreground
// window's input thread (AttachThreadInput, then SetForegroundWindow and
// BringWindowToTop); the dialog opens over its owner. If that helper fails
// to compile or run, the dialog still opens, maybe behind the browser.
const folderScript = `$ProgressPreference = 'SilentlyContinue'
Add-Type -AssemblyName System.Windows.Forms
try {
	Add-Type -Namespace Armarium -Name Foreground -MemberDefinition @'
[DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
[DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr hWnd, IntPtr processId);
[DllImport("kernel32.dll")] static extern uint GetCurrentThreadId();
[DllImport("user32.dll")] static extern bool AttachThreadInput(uint idAttach, uint idAttachTo, bool attach);
[DllImport("user32.dll")] static extern bool SetForegroundWindow(IntPtr hWnd);
[DllImport("user32.dll")] static extern bool BringWindowToTop(IntPtr hWnd);
public static void Take(IntPtr hWnd) {
	uint them = GetWindowThreadProcessId(GetForegroundWindow(), IntPtr.Zero);
	uint me = GetCurrentThreadId();
	bool attached = them != 0 && them != me && AttachThreadInput(me, them, true);
	try { BringWindowToTop(hWnd); SetForegroundWindow(hWnd); }
	finally { if (attached) AttachThreadInput(me, them, false); }
}
'@
} catch {}
# The owner: borderless, 1x1 and fully transparent, centred so the dialog
# opens in the middle of the screen; never in the taskbar.
$owner = New-Object System.Windows.Forms.Form
$owner.FormBorderStyle = 'None'
$owner.ShowInTaskbar = $false
$owner.TopMost = $true
$owner.StartPosition = 'CenterScreen'
$owner.Width = 1
$owner.Height = 1
$owner.Opacity = 0
try {
	$owner.Show()
	try { [Armarium.Foreground]::Take($owner.Handle) } catch {}
	$owner.Activate()
	$d = New-Object System.Windows.Forms.FolderBrowserDialog
	$d.Description = 'Choose a folder for Armarium'
	$d.ShowNewFolderButton = $false
	if ($d.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::OutputEncoding = [Text.Encoding]::UTF8; Write-Output $d.SelectedPath }
} finally {
	$owner.Close()
	$owner.Dispose()
}`

func chooseFolder(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-STA", "-NonInteractive", "-EncodedCommand", encodedCommand(folderScript))
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(string(out))
	if path == "" {
		return "", httpapi.ErrCancelled
	}
	return path, nil
}
