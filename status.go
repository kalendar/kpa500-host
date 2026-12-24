package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const statusSocket = "/run/kpa500-host/status.sock"

// Local diagnostics are read-only. Never marshal the configuration or open a
// second serial connection to a running Host.
type snapshot struct {
	Version, Listen, Device string
	Baud, Clients, Limit    int
	LastRead                time.Time
	Values                  map[string]string
}

func (h *host) snapshot() snapshot {
	v := snapshot{Version: version, Listen: h.cfg.Listen, Device: h.cfg.Device, Baud: h.cfg.Baud, Limit: h.cfg.MaxClients}
	if s := h.active.Load(); s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		v.Clients = len(s.clients)
		v.LastRead = s.lastRead
		v.Values = make(map[string]string, len(s.state))
		for k, val := range s.state {
			v.Values[k] = val
		}
	}
	return v
}

func (h *host) serveStatus() (net.Listener, error) {
	// The directory belongs to this unit and is removed on service stop.
	if st, err := os.Lstat(statusSocket); err == nil && st.Mode()&os.ModeSocket != 0 {
		if err := os.Remove(statusSocket); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("unix", statusSocket)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(statusSocket, 0666); err != nil {
		ln.Close()
		return nil, err
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.SetWriteDeadline(time.Now().Add(time.Second))
			json.NewEncoder(c).Encode(h.snapshot())
			c.Close()
		}
	}()
	return ln, nil
}

func getSnapshot() (snapshot, error) {
	var info snapshot
	c, err := net.DialTimeout("unix", statusSocket, time.Second)
	if err != nil {
		return info, err
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(time.Second))
	err = json.NewDecoder(c).Decode(&info)
	return info, err
}

func (v snapshot) ready() bool {
	return !v.LastRead.IsZero() && time.Since(v.LastRead) < 5*time.Second && v.Values["ON"] != "" &&
		(v.Values["ON"] == "0" || v.Values["FC"] != "")
}

// Wait for the first full polling cycle and a subsequent successful read.
// This also catches units that start but immediately lose the serial port.
func checkLive(timeout time.Duration) (snapshot, error) {
	first := time.Now()
	var v snapshot
	for time.Since(first) < timeout {
		v, _ = getSnapshot()
		if v.ready() && v.LastRead.After(first) {
			return v, nil
		}
		time.Sleep(120 * time.Millisecond)
	}
	return v, errors.New("no fresh amplifier response. Check the USB cable, AC power and 'sudo kpa500 logs'")
}

func (v snapshot) print() {
	fmt.Printf("Host version  %s\nListen        %s\nClients       %d of %d\n", v.Version, v.Listen, v.Clients, v.Limit)
	if v.Device == "simulate" {
		fmt.Println("Device        SIMULATION ONLY")
	} else {
		fmt.Printf("Device        %s (%d baud)\n", v.Device, v.Baud)
	}
	if !v.ready() {
		fmt.Println("Amplifier         Waiting for data")
		return
	}
	a := v.Values

	if a["ON"] == "0" {
		fmt.Println("Power         Off")
		return
	}
	fmt.Printf("Firmware      %s\nSerial        %s\n", a["RVM"], a["SN"])
	mode := "Standby"
	if a["OS"] == "1" {
		mode = "Operate"
	}
	tenth := func(key, unit string) string {
		n, _ := strconv.Atoi(a[key])
		return fmt.Sprintf("%.1f%s", float64(n)/10, unit)
	}
	swr := tenth("SWR", "")
	if a["SWR"] == "000" {
		swr = "No RF"
	}
	fault := a["FL"]
	if fault == "AMP ON" {
		fault = "None"
	}
	fmt.Printf("Power         On\nBand          %s\nMode          %s\nOutput        %s W\nSWR           %s\nVoltage       %s\nCurrent       %s\nTemperature   %s C\nFan minimum   %s\nFault         %s\n", a["BN"], mode, a["W"], swr, tenth("V", " V"), tenth("A", " A"), a["TM"], a["FC"], fault)
}

func showStatus() error {
	state := systemState("is-active")
	fmt.Printf("KPA500 Host\nService       %s\nStartup       %s\n", state, systemState("is-enabled"))
	if state != "active" {
		return nil
	}
	v, err := getSnapshot()
	if err != nil {
		return fmt.Errorf("cannot read live status: %w", err)
	}
	v.print()
	return nil
}

func testDevice() error {
	if systemState("is-active") == "active" {
		v, err := checkLive(5 * time.Second)
		if err != nil {
			return err
		}
		v.print()
		fmt.Println("Polling OK")
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("service stopped. Run sudo kpa500 test for a direct probe")
	}
	c, err := loadConfig(configFile)
	if err != nil {
		return err
	}
	if c.Device == "simulate" {
		fmt.Println("Simulation configured. No hardware to probe.")
		return nil
	}
	if !strings.HasPrefix(c.Device, "/dev/") {
		return errors.New("expected a serial device in /dev")
	}
	return probe(c.Device)
}
