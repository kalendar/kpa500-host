package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func assetName() string {
	arch := runtime.GOARCH
	if arch == "arm" {
		arch = "armv7"
	}
	return "kpa500-host-linux-" + arch
}

func verifyAsset(data []byte, name, manifest string) error {
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	for _, line := range strings.Split(manifest, "\n") {
		if line == hash+"  "+name {
			return nil
		}
	}
	return fmt.Errorf("checksum mismatch for %s", name)
}

func downloadUpdate(lock *os.File) error {
	if repository == "" {
		return errors.New("local build. Run sudo bash install.sh --update from a new verified package")
	}
	if err := newWizard().confirm("Install the latest release from github.com/" + repository + " and restart if active"); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("/var/tmp", "kpa500-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	fetch := func(name string) ([]byte, error) {
		url := "https://github.com/" + repository + "/releases/latest/download/" + name
		path := filepath.Join(dir, name)
		if err := runCommand("curl", "-q", "-fsSL", "--proto", "=https", "--max-time", "90", "--max-filesize", "16777216", "-o", path, url); err != nil {
			return nil, err
		}
		return os.ReadFile(path)
	}
	manifest, err := fetch("SHA256SUMS")
	if err != nil {
		return err
	}
	data, err := fetch(assetName())
	if err != nil {
		return err
	}
	if err = verifyAsset(data, assetName(), string(manifest)); err != nil {
		return err
	}
	bin := filepath.Join(dir, assetName())
	if err = os.Chmod(bin, 0700); err != nil {
		return err
	}
	v, err := exec.Command(bin, "--version").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(v)) == version {
		fmt.Println("Already up to date.")
		return nil
	}
	if err = lock.Close(); err != nil {
		return err
	}
	return runCommand(bin, "apply-update")
}
