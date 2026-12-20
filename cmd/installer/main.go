//go:build windows

// Command installer is the one obvious download: a single exe that installs
// Onceover for the current user, writes the uninstall entry, puts a shortcut in
// the Start menu, and can remove itself again.
//
// It is a Go program rather than an MSI because the whole build then stays one
// toolchain, and because the install can be tested end to end on a runner:
// install silently, check the files, launch the app, uninstall, check they are
// gone.
package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"

	"github.com/Bilalmesk/onceover/internal/icon"
)

//go:embed payload
var payload embed.FS

const (
	appName    = "Onceover"
	exeName    = "onceover.exe"
	uninstName = "uninstall.exe"
)

var (
	user32         = syscall.NewLazyDLL("user32.dll")
	procMessageBox = user32.NewProc("MessageBoxW")
)

func main() {
	silent := flag.Bool("silent", false, "install without any window")
	uninstall := flag.Bool("uninstall", false, "remove Onceover")
	dir := flag.String("dir", "", "install directory (default: %LOCALAPPDATA%\\Programs\\Onceover)")
	desktopIcon := flag.Bool("desktop-icon", true, "put a shortcut on the desktop")
	launchNow := flag.Bool("launch", false, "start Onceover when the install finishes")
	flag.Parse()

	target := *dir
	if target == "" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			base = os.Getenv("USERPROFILE")
		}
		target = filepath.Join(base, "Programs", appName)
	}

	if *uninstall {
		if err := remove(target); err != nil {
			fail(*silent, "Could not remove "+appName, err)
			return
		}
		if !*silent {
			info("Removed "+appName, "Onceover has been removed.")
		}
		return
	}

	if err := install(target, *desktopIcon); err != nil {
		fail(*silent, "Could not install "+appName, err)
		return
	}
	if *launchNow {
		if err := exec.Command(filepath.Join(target, exeName)).Start(); err != nil {
			fmt.Println("warning: could not start the app:", err)
		}
	}
	if !*silent {
		info("Installed", appName+" is installed.\n\nStart it from the Start menu.")
	}
}

// install writes the payload, the uninstaller, the shortcut and the registry
// entry. It is safe to run over an existing install: files are replaced in
// place, which is how an update works.
func install(target string, desktopIcon bool) error {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	if err := extract("payload", target); err != nil {
		return err
	}
	// The icon the shortcuts point at. The app draws its own icon at runtime,
	// but a shortcut and the uninstall entry take theirs from a file, so the
	// installer writes one beside the app.
	icoPath := filepath.Join(target, "onceover.ico")
	if err := os.WriteFile(icoPath, icon.ICO(), 0o644); err != nil {
		fmt.Println("warning: icon:", err)
	}

	// Takes live beside the app, so the first run has somewhere to record to.
	if err := os.MkdirAll(filepath.Join(target, "takes"), 0o755); err != nil {
		return err
	}

	// The uninstaller is this binary, copied next to the app.
	self, err := os.Executable()
	if err == nil {
		if b, err := os.ReadFile(self); err == nil {
			_ = os.WriteFile(filepath.Join(target, uninstName), b, 0o755)
		}
	}

	if err := shortcut(target); err != nil {
		// A missing shortcut is not a failed install.
		fmt.Println("warning: shortcut:", err)
	}
	if desktopIcon {
		if err := desktopShortcut(target); err != nil {
			fmt.Println("warning: desktop shortcut:", err)
		}
	}
	return writeUninstallEntry(target)
}

func remove(target string) error {
	removeShortcut()
	deleteUninstallEntry()

	// The uninstaller cannot delete itself while it is running, so it removes
	// everything else and asks the shell to delete what is left afterwards.
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		p := filepath.Join(target, e.Name())
		if strings.EqualFold(e.Name(), uninstName) {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	cmd := exec.Command("cmd", "/c", "ping", "127.0.0.1", "-n", "3", ">nul", "&", "del", "/f", "/q", filepath.Join(target, uninstName), "&", "rmdir", target)
	return cmd.Start()
}

func extract(root, target string) error {
	return fs.WalkDir(payload, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(target, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		b, err := payload.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dest, b, 0o755)
	})
}

func startMenu() string {
	if appdata := os.Getenv("APPDATA"); appdata != "" {
		return filepath.Join(appdata, "Microsoft", "Windows", "Start Menu", "Programs")
	}
	return ""
}

func shortcut(target string) error {
	dir := startMenu()
	if dir == "" {
		return fmt.Errorf("no Start menu directory")
	}
	lnk := filepath.Join(dir, appName+".lnk")
	// WScript.Shell is the supported way to write a .lnk without a COM
	// implementation of IShellLink in this binary.
	return writeShortcut(lnk, target)
}

// writeShortcut writes a .lnk that points at the app and carries its icon: the
// thing a person double-clicks should look like the app, even though the
// executable has no icon resource of its own.
func writeShortcut(lnk, target string) error {
	script := fmt.Sprintf(
		`$s=(New-Object -ComObject WScript.Shell).CreateShortcut('%s');$s.TargetPath='%s';$s.WorkingDirectory='%s';$s.Description='%s';$s.IconLocation='%s,0';$s.Save()`,
		lnk, filepath.Join(target, exeName), target, appName, filepath.Join(target, "onceover.ico"))
	return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Run()
}

// desktopShortcut is the same shortcut, on the desktop.
func desktopShortcut(target string) error {
	desk := os.Getenv("USERPROFILE")
	if desk == "" {
		return fmt.Errorf("no user profile directory")
	}
	dir := filepath.Join(desk, "Desktop")
	if _, err := os.Stat(dir); err != nil {
		// OneDrive moves the desktop on some machines.
		if alt := os.Getenv("OneDrive"); alt != "" {
			dir = filepath.Join(alt, "Desktop")
		}
	}
	return writeShortcut(filepath.Join(dir, appName+".lnk"), target)
}

func removeShortcut() {
	if dir := startMenu(); dir != "" {
		_ = os.Remove(filepath.Join(dir, appName+".lnk"))
	}
	if home := os.Getenv("USERPROFILE"); home != "" {
		_ = os.Remove(filepath.Join(home, "Desktop", appName+".lnk"))
	}
	if od := os.Getenv("OneDrive"); od != "" {
		_ = os.Remove(filepath.Join(od, "Desktop", appName+".lnk"))
	}
}

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + appName

func writeUninstallEntry(target string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.WRITE)
	if err != nil {
		return err
	}
	defer k.Close()
	vals := map[string]string{
		"DisplayName":     appName,
		"DisplayVersion":  version,
		"DisplayIcon":     filepath.Join(target, "onceover.ico"),
		"Publisher":       "Bilal Meskine",
		"InstallLocation": target,
		"UninstallString": fmt.Sprintf(`"%s" --uninstall`, filepath.Join(target, uninstName)),
	}
	for name, v := range vals {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	return nil
}

func deleteUninstallEntry() {
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallKey)
}

func info(title, text string) {
	box(title, text, 0x00000040) // MB_ICONINFORMATION
}

func fail(silent bool, title string, err error) {
	fmt.Println("error:", err)
	if !silent {
		box(title, err.Error(), 0x00000010) // MB_ICONERROR
	}
	os.Exit(1)
}

func box(title, text string, flags uintptr) {
	t, _ := syscall.UTF16PtrFromString(title)
	b, _ := syscall.UTF16PtrFromString(text)
	procMessageBox.Call(0, uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(t)), flags)
}
