package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

var version = "dev"
var repository string

const (
	service     = "kpa500-host.service"
	configFile  = "/etc/kpa500-host.json"
	unitFile    = "/etc/systemd/system/" + service
	hostFile    = "/usr/local/bin/kpa500-host"
	cliFile     = "/usr/local/bin/kpa500"
	noticesFile = "/usr/local/share/kpa500-host/THIRD-PARTY.txt"
)

//go:embed deploy/kpa500-host.service
var unitTemplate string

//go:embed LICENSE
var licenseText string

//go:embed deploy/THIRD-PARTY.txt
var thirdPartyText string

var notices = []byte(licenseText + "\n" + thirdPartyText)

const help = `KPA500 Host

  kpa500 status         Show the service, connections and amplifier readings
  kpa500 test           Check for fresh amplifier data without sending controls
  kpa500 version        Print the installed version
  sudo kpa500 logs      Show the last 60 journal entries
  sudo kpa500 setup     Change the device, network or login
  sudo kpa500 start     Start and check the service
  sudo kpa500 stop      Stop the service
  sudo kpa500 restart   Restart and check the service
  sudo kpa500 update    Install the latest GitHub release
  sudo kpa500 uninstall Remove the service and optionally its configuration`

func runCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func systemState(what string) string {
	b, _ := exec.Command("systemctl", what, service).Output()
	if len(b) == 0 {
		return "unknown"
	}
	return strings.TrimSpace(string(b))
}

// Explicit operator requests should still work after several rapid setup
// changes. Leave systemd's normal crash-loop protection in place.
func controlService(action string) error {
	if action == "start" || action == "restart" {
		exec.Command("systemctl", "reset-failed", service).Run()
	}
	return runCommand("systemctl", action, service)
}

func manage(args []string) error {
	if len(args) == 0 {
		fmt.Println(help)
		return nil
	}
	if len(args) != 1 {
		return errors.New(help)
	}
	action := args[0]
	switch action {
	case "help", "--help", "-h":
		fmt.Println(help)
		return nil
	case "version", "--version":
		fmt.Println(version)
		return nil
	}
	if runtime.GOOS != "linux" {
		return errors.New("the installer and manager require Linux with systemd")
	}
	os.Setenv("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	os.Setenv("LC_ALL", "C")
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return errors.New("a running systemd system manager is required")
	}
	switch action {
	case "status":
		return showStatus()
	case "test":
		return testDevice()
	case "logs":
		return runCommand("journalctl", "-u", service, "-n", "60", "--no-pager")
	case "install", "setup", "start", "stop", "restart", "update", "apply-update", "uninstall":
	default:
		return errors.New(help)
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("run sudo kpa500 %s", action)
	}
	// Serialize updates, setup and service operations. Never lock the serial device here.
	lock, err := os.OpenFile("/run/kpa500-host-admin.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("another kpa500 management command is running")
	}
	switch action {
	case "install", "setup", "apply-update":
		return install(action)
	case "update":
		return downloadUpdate(lock)
	case "uninstall":
		return uninstall()
	case "start", "stop", "restart":
		if err = controlService(action); err != nil {
			return err
		}
		if action == "stop" {
			fmt.Println("KPA500 Host stopped")
			return nil
		}
		v, err := checkLive(7 * time.Second)
		if err != nil {
			return err
		}
		v.print()
	}
	return nil
}

func uninstall() error {
	w := newWizard()
	if err := w.confirm("Stop and uninstall the system KPA500 Host"); err != nil {
		return err
	}
	purge, err := w.ask("Delete credentials and settings too? (y/N)", "n")
	if err != nil {
		return err
	}
	if err := runCommand("systemctl", "disable", "--now", service); err != nil {
		return err
	}
	files := []string{unitFile, noticesFile, cliFile, hostFile}
	if strings.EqualFold(purge, "y") || strings.EqualFold(purge, "yes") {
		files = append(files, configFile)
	} else {
		fmt.Println("Kept", configFile)
	}
	for _, name := range files {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	os.Remove(filepath.Dir(noticesFile)) // only if empty
	if err := runCommand("systemctl", "daemon-reload"); err != nil {
		return err
	}
	fmt.Println("Host removed. The locked service account is retained for reinstalls.")
	return nil
}
