package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Use the actual adapter's group (dialout on Ubuntu, uucp on Arch/Omarchy).
// Never grant access to a privileged or unrelated group.
func deviceGroup(device string) (string, error) {
	if device == "simulate" {
		return "", nil
	}
	if !validPort(device) {
		return "", fmt.Errorf("USB serial adapter %s unavailable", device)
	}
	st, err := os.Stat(device)
	if err != nil {
		return "", err
	}
	gid := strconv.Itoa(int(st.Sys().(*syscall.Stat_t).Gid))
	group, err := user.LookupGroupId(gid)
	if err != nil {
		return "", err
	}
	if (group.Name != "dialout" && group.Name != "uucp") || st.Mode().Perm()&0060 != 0060 {
		return "", fmt.Errorf("%s needs group read/write access for dialout or uucp (currently %s, %04o)", device, group.Name, st.Mode().Perm())
	}
	return group.Name, nil
}

func serviceGroup() (int, error) {
	const name = "kpa500-host"
	u, err := user.Lookup(name)
	if _, missing := err.(user.UnknownUserError); missing {
		nologin, err := exec.LookPath("nologin")
		if err != nil {
			return 0, err
		}
		if err = runCommand("useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent", "--shell", nologin, name); err != nil {
			return 0, err
		}
		u, err = user.Lookup(name)
		if err != nil {
			return 0, err
		}
	} else if err != nil {
		return 0, err
	}
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0, err
	}
	if u.Uid == "0" || u.Gid != g.Gid || g.Gid == "0" {
		return 0, errors.New("unexpected kpa500-host service account")
	}
	return strconv.Atoi(g.Gid)
}

// Each replacement is atomic. In-memory backups avoid leaving old credentials
// on disk and let a failed setup or upgrade restore the prior service.
type fileChange struct {
	path    string
	content []byte
	mode    os.FileMode
	gid     int
}

func (f fileChange) write() error {
	if f.content == nil {
		return os.Remove(f.path)
	}
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".kpa500-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(f.content); err == nil {
		err = tmp.Chown(0, f.gid)
	}
	if err == nil {
		err = tmp.Chmod(f.mode)
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), f.path)
}

func backup(path string) (fileChange, error) {
	f := fileChange{path: path}
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return f, fmt.Errorf("refusing to replace %s", path)
	}
	f.content, err = os.ReadFile(path)
	f.mode = st.Mode().Perm()
	f.gid = int(st.Sys().(*syscall.Stat_t).Gid)
	return f, err
}

func apply(changes []fileChange, start bool) (result error) {
	running := systemState("is-active") == "active"
	enabled := systemState("is-enabled") == "enabled"
	var undo []fileChange
	defer func() {
		if result == nil {
			return
		}
		fmt.Fprintln(os.Stderr, "Installation failed. Restoring prior files.")
		if !running {
			exec.Command("systemctl", "stop", service).Run()
		}
		if !enabled {
			exec.Command("systemctl", "disable", service).Run()
		}
		for i := len(undo) - 1; i >= 0; i-- {
			result = errors.Join(result, undo[i].write())
		}
		result = errors.Join(result, runCommand("systemctl", "daemon-reload"))
		if running {
			result = errors.Join(result, controlService("restart"))
		}
	}()
	for _, f := range changes {
		old, err := backup(f.path)
		if err != nil {
			return err
		}
		if err = f.write(); err != nil {
			return err
		}
		undo = append(undo, old)
	}
	if err := runCommand("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if start && !enabled {
		if err := runCommand("systemctl", "enable", service); err != nil {
			return err
		}
	}
	if running || start {
		if err := controlService("restart"); err != nil {
			return err
		}
		v, err := checkLive(8 * time.Second)
		if err != nil {
			return err
		}
		v.print()
	}
	return nil
}

func install(action string) error {
	fmt.Printf("\nKPA500 Host %s\n", version)
	c, err := loadConfig(configFile)
	fresh := os.IsNotExist(err)
	if err != nil && !fresh {
		return err
	}
	if fresh && action == "apply-update" {
		return errors.New("no configuration to upgrade. Run the installer first")
	}
	if _, err := os.Stat(cliFile); err == nil {
		if _, err := os.Stat(unitFile); err != nil {
			return errors.New("an unrelated kpa500 command may already exist in /usr/local/bin")
		}
	}
	editor := fresh || action == "setup"
	oldPassword := c.Password
	if editor {
		c, err = newWizard().configure(c)
		if err != nil {
			return err
		}
	} else {
		fmt.Println("Keeping existing settings and credentials.")
	}
	if current, e := getSnapshot(); e != nil || current.Listen != c.Listen {
		if systemState("is-active") != "active" || e == nil {
			listener, err := net.Listen("tcp", c.Listen)
			if err != nil {
				return fmt.Errorf("check listen address or competing Host: %w", err)
			}
			listener.Close()
		}
	}
	group, err := deviceGroup(c.Device)
	if err != nil {
		return err
	}
	if group != "" {
		fmt.Println("Serial access group:", group)
	}
	gid, err := serviceGroup()
	if err != nil {
		return err
	}
	unit := strings.ReplaceAll(unitTemplate, "@SERIAL_GROUP@", group)
	var changes []fileChange
	if editor {
		data, err := json.MarshalIndent(c, "", "    ")
		if err != nil {
			return err
		}
		changes = append(changes, fileChange{configFile, append(data, '\n'), 0640, gid})
	}
	if action != "setup" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		bin, err := os.ReadFile(exe)
		if err != nil {
			return err
		}
		changes = append(changes, fileChange{hostFile, bin, 0755, 0}, fileChange{cliFile, bin, 0755, 0}, fileChange{noticesFile, notices, 0644, 0})
	}
	changes = append(changes, fileChange{unitFile, []byte(unit), 0644, 0})
	if err = apply(changes, action != "apply-update"); err != nil {
		return err
	}
	if action == "apply-update" {
		fmt.Println("Update complete.")
		return nil
	}
	ip, port, _ := net.SplitHostPort(c.Listen)
	fmt.Printf("\nReady for Windows Remote\nHost / IP     %s\nTCP port      %s\nUsername      %s\n", ip, port, c.Username)
	if oldPassword != c.Password {
		fmt.Println("Password     ", c.Password)
	} else {
		fmt.Println("Password      Unchanged")
	}
	if ip == "127.0.0.1" {
		fmt.Println("Local access only. Use sudo kpa500 setup to choose a LAN address.")
	}
	if _, err := exec.LookPath("ufw"); err == nil && ip != "127.0.0.1" {
		fmt.Printf("\nIf UFW blocks Remote, replace WINDOWS_IP with the Windows computer's IP:\nsudo ufw allow from WINDOWS_IP to %s port %s proto tcp\n", ip, port)
	}
	fmt.Println("Check live status with kpa500 status")
	return nil
}
