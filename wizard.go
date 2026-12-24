package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/term"
)

type wizard struct {
	input *bufio.Reader
	tty   bool
}

func newWizard() *wizard {
	return &wizard{bufio.NewReader(os.Stdin), term.IsTerminal(int(os.Stdin.Fd()))}
}

func (w *wizard) ask(label, def string) (string, error) {
	fmt.Print(label)
	if def != "" {
		fmt.Printf(" [%s]", def)
	}
	fmt.Print(": ")
	text, err := w.input.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("setup cancelled while reading %s: %w", label, err)
	}
	if text = strings.TrimSpace(text); text == "" {
		text = def
	}
	return text, nil
}

func (w *wizard) number(label string, def, min, max int) (int, error) {
	for {
		raw, err := w.ask(label, strconv.Itoa(def))
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(raw)
		if err == nil && n >= min && n <= max {
			return n, nil
		}
		fmt.Printf("Enter a number from %d to %d.\n", min, max)
	}
}

func (w *wizard) confirm(label string) error {
	answer, err := w.ask(label+" (y/N)", "")
	if err != nil {
		return err
	}
	if !strings.EqualFold(answer, "yes") && !strings.EqualFold(answer, "y") {
		return errors.New("cancelled, no changes applied")
	}
	return nil
}

func (w *wizard) password(old string) (string, error) {
	prompt := "generate a random password"
	if old != "" {
		prompt = "keep existing password"
	}
	fmt.Printf("Password [Enter to %s]: ", prompt)
	var data []byte
	var err error
	if w.tty {
		data, err = term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
	} else {
		data, err = w.input.ReadBytes('\n')
		if err == nil {
			data = data[:len(data)-1]
		}
	}
	if err != nil {
		return "", err
	}
	if len(data) != 0 {
		return string(data), nil
	}
	if old != "" {
		return old, nil
	}
	var secret [12]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(secret[:]), nil
}

// Prefer the stable symlink; list each physical adapter only once.
func serialPaths() []string {
	seen := map[string]bool{}
	var out []string
	for _, pattern := range []string{"/dev/serial/by-id/*", "/dev/ttyUSB*", "/dev/ttyACM*"} {
		names, _ := filepath.Glob(pattern)
		for _, name := range names {
			target, err := filepath.EvalSymlinks(name)
			if err == nil && !seen[target] && validPort(name) {
				seen[target] = true
				out = append(out, name)
			}
		}
	}
	return out
}

func validPort(name string) bool {
	path, err := filepath.EvalSymlinks(name)
	if err != nil {
		return false
	}
	for _, prefix := range []string{"/dev/ttyUSB", "/dev/ttyACM", "/dev/ttyS"} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			if _, err := strconv.ParseUint(rest, 10, 32); err == nil {
				st, err := os.Stat(path)
				return err == nil && st.Mode()&os.ModeCharDevice != 0
			}
		}
	}
	return false
}

func (w *wizard) device(c *config) error {
	for {
		ports := serialPaths()
		def := c.Device

		fmt.Println("\nSelect only the serial adapter connected to the RS-232 PC port. Leave the KAT500 adapter alone. Power on the KPA500 for initial setup.")
		for i, name := range ports {
			fmt.Printf("  %d  %s\n", i+1, name)
		}
		if len(ports) == 0 {
			fmt.Println("No USB serial ports found. Check the USB cable and AC power, then retry.")
		}
		choice, err := w.ask("Port number, /dev/path, retry or simulate", def)
		if err != nil {
			return err
		}
		if choice == "retry" {
			continue
		}
		if choice == "simulate" {
			c.Device = choice
			fmt.Println("SIMULATION ONLY. No hardware will be controlled.")
			return nil
		}
		if i, err := strconv.Atoi(choice); err == nil && i > 0 && i <= len(ports) {
			choice = ports[i-1]
		}
		if !validPort(choice) {
			fmt.Println("Choose a serial adapter from the list or type simulate.")
			continue
		}
		if v, err := getSnapshot(); err == nil && v.Device != "simulate" {
			a, _ := os.Stat(v.Device)
			b, _ := os.Stat(choice)
			if a != nil && b != nil && os.SameFile(a, b) {
				if !v.ready() {
					fmt.Println("Current device is offline. Stop the service before probing it again.")
					continue
				}
				c.Device, c.Baud = choice, v.Baud
				fmt.Printf("Using connected KPA500 %s, firmware %s, %d baud\n", v.Values["SN"], v.Values["RVM"], c.Baud)
				return nil
			}
		}
		id, baud, err := detect(choice)
		if err != nil {
			fmt.Printf("Probe failed: %v. Verify the RS-232 PC port and close other serial programs.\n", err)
			continue
		}
		if id.firmware == "" {
			fmt.Println("Turn on the amplifier for firmware verification.")
			continue
		}
		fw, _ := strconv.ParseFloat(id.firmware, 64)
		if fw < 1.33 {
			fmt.Printf("Firmware %s is too old. Version 1.33 or newer required.\n", id.firmware)
			continue
		}
		fmt.Printf("KPA500 serial %s, firmware %s, %d baud\n", id.number, id.firmware, baud)
		c.Device, c.Baud = choice, baud
		return nil
	}
}

func addresses() []string {
	var lan, other []string
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			ip, _, err := net.ParseCIDR(a.String())
			if err != nil || ip.To4() == nil || ip.IsLoopback() {
				continue
			}
			if ip.IsPrivate() && !strings.HasPrefix(iface.Name, "docker") && !strings.HasPrefix(iface.Name, "br-") {
				lan = append(lan, ip.String())
			} else {
				other = append(other, ip.String())
			}
		}
	}
	return append(append(lan, other...), "127.0.0.1")
}

func (w *wizard) configure(old config) (config, error) {
	c := old
	if err := w.device(&c); err != nil {
		return c, err
	}
	ips := addresses()
	fmt.Printf("\nAvailable IPv4 addresses: %s\n", strings.Join(ips, ", "))
	fmt.Println("Use a trusted LAN. Remote sends plaintext credentials and allows monitoring without a valid password.")
	ip, port, _ := net.SplitHostPort(c.Listen)
	if old.Device == "" || !slices.Contains(ips, ip) {
		ip = ips[0]
	}
	for {
		addr, err := w.ask("Server IPv4 address", ip)
		if err != nil {
			return c, err
		}
		if slices.Contains(ips, addr) {
			ip = addr
			break
		}
		fmt.Println("Choose an address assigned to this computer.")
	}
	n, _ := strconv.Atoi(port)
	p, err := w.number("TCP port", n, 1024, 65535)
	if err != nil {
		return c, err
	}
	c.Listen = net.JoinHostPort(ip, strconv.Itoa(p))
	if c.Username == "" {
		c.Username = "operator"
	}
	if c.Username, err = w.ask("Control username", c.Username); err != nil {
		return c, err
	}
	if c.Password, err = w.password(c.Password); err != nil {
		return c, err
	}
	if c.MaxClients, err = w.number("Maximum clients", c.MaxClients, 1, 1024); err != nil {
		return c, err
	}
	if c.MaxHours, err = w.number("Session hours (0 disables expiry)", c.MaxHours, 0, 8760); err != nil {
		return c, err
	}
	if err = c.validate(); err != nil {
		return c, err
	}
	fmt.Printf("\nDevice %s  |  Server %s  |  User %s\n", c.Device, c.Listen, c.Username)
	return c, w.confirm("Apply and start the Host? This disconnects any current clients")
}
