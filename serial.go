package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.bug.st/serial"
)

type device interface {
	query(string) (string, error)
	set(string) error
	Close() error
}

type serialLink struct {
	port    io.ReadWriteCloser
	pending string
	timeout time.Duration
}

func openSerial(path string, baud int, timeout time.Duration) (*serialLink, error) {
	p, err := serial.Open(path, &serial.Mode{BaudRate: baud, DataBits: 8, Parity: serial.NoParity, StopBits: serial.OneStopBit})
	if err != nil {
		return nil, err
	}
	if err = p.SetReadTimeout(20 * time.Millisecond); err != nil {
		p.Close()
		return nil, err
	}
	if err = p.ResetInputBuffer(); err != nil {
		p.Close()
		return nil, err
	}
	return &serialLink{port: p, timeout: timeout}, nil
}

func (l *serialLink) Close() error { return l.port.Close() }
func (l *serialLink) write(raw string) error {
	n, err := io.WriteString(l.port, raw)
	if err == nil && n != len(raw) {
		return io.ErrShortWrite
	}
	return err
}

// The bootloader interprets an uppercase P immediately, even within
// another command. Use lowercase p for the speaker in all states.
func (l *serialLink) set(cmd string) error {
	if cmd == "P" {
		return l.write("P")
	}
	if cmd == "" {
		return l.write(";")
	}
	return l.write("^" + strings.ReplaceAll(cmd, "P", "p") + ";")
}

var errTimeout = errors.New("serial response timeout")

func (l *serialLink) frame(cmd string) (string, error) {
	if err := l.set(cmd); err != nil {
		return "", err
	}
	var buf [128]byte
	deadline := time.Now().Add(l.timeout)
	for time.Now().Before(deadline) {
		if len(l.pending) > 256 {
			return "", errors.New("oversize serial frame")
		}
		if frame, rest, ok := strings.Cut(l.pending, ";"); ok {
			l.pending = rest
			frame = strings.TrimSpace(frame)
			if frame == "" {
				continue
			}
			if !strings.HasPrefix(frame, "^"+cmd) {
				return "", fmt.Errorf("unexpected frame %q for %s", frame, cmd)
			}
			return frame[1:], nil
		}
		n, err := l.port.Read(buf[:])
		if err != nil {
			return "", err
		}
		l.pending += string(buf[:n])
	}
	return "", fmt.Errorf("%s: %w", cmd, errTimeout)
}

// An echoed query or silence alone cannot establish that an amplifier
// is off. Require the documented single-byte bootloader identity first.
func (l *serialLink) query(cmd string) (string, error) {
	reply, err := l.frame(cmd)
	if cmd != "ON" || !(errors.Is(err, errTimeout) || err == nil && (reply == "ON" || reply == "ON0")) {
		return reply, err
	}
	l.pending = ""
	// A timeout may also mean the running firmware missed a reply.
	// Terminate the probe so I cannot prefix the next framed query.
	if err := l.write("I;"); err != nil {
		return "", err
	}
	var buf [64]byte
	var name string
	deadline := time.Now().Add(l.timeout)
	for time.Now().Before(deadline) && len(name) < 64 {
		n, err := l.port.Read(buf[:])
		if err != nil {
			return "", err
		}
		name += string(buf[:n])
		id := strings.Trim(name, " \r\n;")
		if id == "KPA500" || id == "IKPA500" {
			return "ON0", nil
		}
	}
	return "", errors.New("no KPA500 bootloader identification")
}

type identity struct{ firmware, number string }

func identify(d device) (identity, error) {
	on, err := readValue(d, "ON")
	if err != nil || on == "0" {
		return identity{}, err
	}
	return runningIdentity(d)
}
func runningIdentity(d device) (identity, error) {
	var id identity
	var err error
	if id.firmware, err = readValue(d, "RVM"); err != nil {
		return id, err
	}
	if id.number, err = readValue(d, "SN"); err != nil {
		return id, err
	}
	return id, nil
}

func readValue(d device, key string) (string, error) {
	raw, err := d.query(key)
	if err != nil {
		return "", err
	}
	return valueFor(key, raw)
}
