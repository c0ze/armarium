package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/c0ze/armarium/internal/httpapi"
	"golang.org/x/sys/windows"
)

// chooseFolder shows Windows' own folder picker (IFileOpenDialog, the
// Explorer-style one) from this process, opening in start when it is set.
//
// It used to run the classic "Browse For Folder" dialog in PowerShell, which
// cost seconds per pick: starting powershell.exe, compiling the foreground
// helper with Add-Type, and shutting down again before the path came back
// (REPLY-33 §2). If the native dialog can't be created at all, that script
// is still the fallback.
func chooseFolder(ctx context.Context, start string) (string, error) {
	path, err := nativeFolderDialog(ctx, start)
	if errors.Is(err, errNoNativeDialog) {
		return powershellFolderDialog(ctx, start)
	}
	return path, err
}

var errNoNativeDialog = errors.New("the folder dialog is not available")

var (
	ole32   = windows.NewLazySystemDLL("ole32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	user32  = windows.NewLazySystemDLL("user32.dll")

	procCoCreateInstance            = ole32.NewProc("CoCreateInstance")
	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	procCreateWindowExW             = user32.NewProc("CreateWindowExW")
	procDestroyWindow               = user32.NewProc("DestroyWindow")
	procIsWindow                    = user32.NewProc("IsWindow")
	procSetLayeredWindowAttributes  = user32.NewProc("SetLayeredWindowAttributes")
	procGetForegroundWindow         = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId    = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput           = user32.NewProc("AttachThreadInput")
	procSetForegroundWindow         = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop            = user32.NewProc("BringWindowToTop")
	procGetSystemMetrics            = user32.NewProc("GetSystemMetrics")
	procPostMessageW                = user32.NewProc("PostMessageW")
	clsidFileOpenDialog             = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidIFileOpenDialog              = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidIShellItem                   = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

const (
	clsctxInprocServer = 0x1
	// FOS_NOCHANGEDIR | FOS_PICKFOLDERS | FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST
	folderOptions  = 0x8 | 0x20 | 0x40 | 0x800
	sigdnFilesys   = 0x80058000 // SIGDN_FILESYSPATH
	errorCancelled = 0x800704C7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
	wmClose        = 0x0010

	wsPopup        = 0x80000000
	wsVisible      = 0x10000000
	wsExToolWindow = 0x00000080
	wsExTopmost    = 0x00000008
	wsExLayered    = 0x00080000
	lwaAlpha       = 0x2
	smCxScreen     = 0
	smCyScreen     = 1
)

// The methods used, by their index in the COM vtables (IUnknown's three
// first, then IModalWindow::Show, then IFileDialog's in declaration order).
const (
	vtRelease        = 2
	vtShow           = 3
	vtSetOptions     = 9
	vtGetOptions     = 10
	vtSetFolder      = 12
	vtSetTitle       = 17
	vtGetResult      = 20
	vtGetDisplayName = 5 // IShellItem
)

// comObject is a COM interface pointer: a pointer to its method table.
type comObject struct{ vtbl *[32]uintptr }

func release(obj *comObject) {
	if obj != nil {
		syscall.SyscallN(obj.vtbl[vtRelease], uintptr(unsafe.Pointer(obj)))
	}
}

type dialogResult struct {
	path string
	err  error
}

// nativeFolderDialog runs the dialog on a thread of its own: COM and the
// dialog's window need one single-threaded apartment for their whole life.
// errNoNativeDialog means nothing was shown.
func nativeFolderDialog(ctx context.Context, start string) (string, error) {
	done := make(chan dialogResult, 1)
	owners := make(chan uintptr, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with the goroutine
		path, err := showFolderDialog(start, owners)
		done <- dialogResult{path, err}
	}()
	var owner uintptr
	stop, cancelled := ctx.Done(), false
	for {
		select {
		case r := <-done:
			if cancelled && r.err == nil {
				return "", ctx.Err()
			}
			return r.path, r.err
		case owner = <-owners:
		case <-stop:
			// The request is gone (Armarium is stopping, or the page was
			// closed): close the dialog by closing its owner window.
			stop, cancelled = nil, true
		}
		if cancelled && owner != 0 {
			procPostMessageW.Call(owner, wmClose, 0, 0)
			owner = 0
		}
	}
}

func showFolderDialog(start string, owners chan<- uintptr) (string, error) {
	if err := procCoCreateInstance.Find(); err != nil {
		return "", errNoNativeDialog
	}
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return "", errNoNativeDialog
	}
	defer windows.CoUninitialize()
	var dlg *comObject
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIFileOpenDialog)), uintptr(unsafe.Pointer(&dlg))); uint32(hr) != 0 || dlg == nil {
		return "", errNoNativeDialog
	}
	defer release(dlg)

	var opts uint32
	syscall.SyscallN(dlg.vtbl[vtGetOptions], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&opts)))
	if hr, _, _ := syscall.SyscallN(dlg.vtbl[vtSetOptions], uintptr(unsafe.Pointer(dlg)), uintptr(opts|folderOptions)); uint32(hr) != 0 {
		return "", errNoNativeDialog
	}
	if title, err := windows.UTF16PtrFromString("Choose a folder for Armarium"); err == nil {
		syscall.SyscallN(dlg.vtbl[vtSetTitle], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(title)))
	}
	if start != "" {
		if p, err := windows.UTF16PtrFromString(start); err == nil {
			var item *comObject
			if hr, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(p)), 0,
				uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&item))); uint32(hr) == 0 && item != nil {
				syscall.SyscallN(dlg.vtbl[vtSetFolder], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(item)))
				release(item)
			}
		}
	}

	owner := frontOwner()
	if owner != 0 {
		owners <- owner
		defer func() {
			if ok, _, _ := procIsWindow.Call(owner); ok != 0 {
				procDestroyWindow.Call(owner)
			}
		}()
	}
	switch hr, _, _ := syscall.SyscallN(dlg.vtbl[vtShow], uintptr(unsafe.Pointer(dlg)), owner); {
	case uint32(hr) == errorCancelled:
		return "", httpapi.ErrCancelled
	case uint32(hr) != 0:
		// The owner was closed under it (the request went away), or the
		// dialog failed after it was shown: nothing was chosen.
		return "", httpapi.ErrCancelled
	}
	var item *comObject
	if hr, _, _ := syscall.SyscallN(dlg.vtbl[vtGetResult], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&item))); uint32(hr) != 0 || item == nil {
		return "", httpapi.ErrCancelled
	}
	defer release(item)
	var name *uint16
	if hr, _, _ := syscall.SyscallN(item.vtbl[vtGetDisplayName], uintptr(unsafe.Pointer(item)), sigdnFilesys, uintptr(unsafe.Pointer(&name))); uint32(hr) != 0 || name == nil {
		//lint:ignore ST1005 shown to the owner as a sentence
		return "", errors.New("Choose a folder on a drive, or type its path.")
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	return windows.UTF16PtrToString(name), nil
}

// frontOwner makes the dialog's owner: an invisible 1x1 window in the middle
// of the screen, brought in front of the browser.
//
// The owner clicks "Choose folder…" in the browser, so the browser owns the
// foreground, and Windows doesn't let the tray app take it: a dialog of ours
// would open behind the browser. Attaching to the foreground window's input
// thread lets this thread bring its own window to the front; the dialog then
// opens over it. 0 means no owner: the dialog still opens, maybe behind.
func frontOwner() uintptr {
	class, _ := windows.UTF16PtrFromString("STATIC") // a system class: nothing to register
	title, _ := windows.UTF16PtrFromString("Armarium")
	cx, _, _ := procGetSystemMetrics.Call(smCxScreen)
	cy, _, _ := procGetSystemMetrics.Call(smCyScreen)
	owner, _, _ := procCreateWindowExW.Call(wsExToolWindow|wsExTopmost|wsExLayered,
		uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), wsPopup|wsVisible,
		cx/2, cy/2, 1, 1, 0, 0, 0, 0)
	if owner == 0 {
		return 0
	}
	procSetLayeredWindowAttributes.Call(owner, 0, 0, lwaAlpha) // fully transparent
	fg, _, _ := procGetForegroundWindow.Call()
	them, _, _ := procGetWindowThreadProcessId.Call(fg, 0)
	me := uintptr(windows.GetCurrentThreadId())
	attached := false
	if them != 0 && them != me {
		r, _, _ := procAttachThreadInput.Call(me, them, 1)
		attached = r != 0
	}
	procBringWindowToTop.Call(owner)
	procSetForegroundWindow.Call(owner)
	if attached {
		procAttachThreadInput.Call(me, them, 0)
	}
	return owner
}

// The fallback: the classic dialog in PowerShell. The browser owns the
// foreground, and Windows doesn't let this PowerShell (a child of the tray
// app) take it: a dialog owned by a hidden form opens behind the browser. So
// the script shows an invisible owner form and brings it to the front by
// attaching to the foreground window's input thread (AttachThreadInput, then
// SetForegroundWindow and BringWindowToTop); the dialog opens over its owner.
// If that helper fails to compile or run, the dialog still opens, maybe
// behind the browser. $env:ARMARIUM_START is the folder to open in.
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
	if ($env:ARMARIUM_START -and (Test-Path -LiteralPath $env:ARMARIUM_START -PathType Container)) { $d.SelectedPath = $env:ARMARIUM_START }
	if ($d.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::OutputEncoding = [Text.Encoding]::UTF8; Write-Output $d.SelectedPath }
} finally {
	$owner.Close()
	$owner.Dispose()
}`

func powershellFolderDialog(ctx context.Context, start string) (string, error) {
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-STA", "-NonInteractive", "-EncodedCommand", encodedCommand(folderScript))
	cmd.Env = append(os.Environ(), "ARMARIUM_START="+start)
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
