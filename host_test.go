package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type scriptPort struct {
	strings.Builder
	reads []string
}

func (p *scriptPort) Read(b []byte) (int, error) {
	if len(p.reads) == 0 {
		return 0, io.EOF
	}
	chunk := p.reads[0]
	p.reads = p.reads[1:]
	return copy(b, chunk), nil
}
func (*scriptPort) Close() error { return nil }

func TestConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	for _, extra := range []string{"", `,"max_clients":0`, `,"max_hours":-1`, `,"baud":150`, `,"x":1`, `,"timeout_ms":5`, `,"password":""`, `,"username":"a::b"`} {
		if err := os.WriteFile(path, []byte(`{"device":"simulate","username":"test","password":"demo"`+extra+"}"), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := loadConfig(path)
		if (err == nil) != (extra == "") {
			t.Fatal(extra, err)
		}
	}
}

type client struct {
	net.Conn
	r *bufio.Reader
	t *testing.T
}

func (c client) send(msg string) {
	c.t.Helper()
	if _, err := io.WriteString(c, msg+"\n"); err != nil {
		c.t.Fatal(err)
	}
}
func (c client) until(want string) {
	c.t.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	var received []string
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			c.t.Fatalf("waiting for %s: %v after %q", want, err, received)
		}
		if line == want+"\n" {
			return
		}
		received = append(received, line)
	}
}

func TestClients(t *testing.T) {
	h := &host{cfg: config{Username: "op", Password: "test", MaxClients: 2}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := newSimulator()
	deviceDone := make(chan error, 1)
	go func() { deviceDone <- h.runDevice(ctx, d) }()
	for end := time.Now().Add(time.Second); h.active.Load() == nil; {
		if time.Now().After(end) {
			t.Fatal("no device")
		}
		time.Sleep(time.Millisecond)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() { done <- h.serve(ctx, ln) }()
	connect := func() client {
		c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return client{c, bufio.NewReader(c), t}
	}
	monitor := connect()
	monitor.send("server::login::op::bad\r")
	monitor.until("server::login::invalid::Invalid password provided. Remote control will not be allowed.")
	monitor.until("amp::meter::SWR::000")
	monitor.send("amp::button::PWR::0")
	op := connect()
	op.send("server::login::op::test")
	op.until("server::login::valid")
	op.until("amp::dropdown::Band::20m")
	third := connect()
	third.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := third.r.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("connection cap: %v", err)
	}
	op.send("amp::button::PWR::0;^OS1;\n\namp::dropdown::Band::40m")
	monitor.until("amp::dropdown::Band::40m")
	op.until("amp::dropdown::Band::40m")
	for _, cmd := range []string{"button::OPER::1", "button::STBY::1", "button::SPKR::0", "slider::Fan Speed::3", "slider::PWR Meter Hold::6", "button::PWR::0", "button::PWR::1"} {
		op.send("amp::" + cmd)
		monitor.until("amp::" + cmd)
	}
	op.send("server::login::op::bad\namp::button::PWR::0")
	op.until("server::login::invalid::Invalid password provided. Remote control will not be allowed.")
	time.Sleep(300 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-deviceDone; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if d.values["ON"] != "ON1" || h.active.Load() != nil {
		t.Fatal("invalid power or stale session")
	}
}

type inhibited struct {
	*simulator
	writes int
}

func (d *inhibited) set(cmd string) error { d.writes++; return nil }

func TestIgnoredWrite(t *testing.T) {
	d := &inhibited{simulator: newSimulator()}
	s := newStation(identity{})
	ctx := context.Background()
	if err := s.power(d, true); err != nil {
		t.Fatal(err)
	}
	if err := s.control(ctx, d, action{"BN03", "BN"}); err != nil {
		t.Fatal(err)
	}
	if d.writes != 1 || s.state["BN"] != "20m" {
		t.Fatal("retried or reported unconfirmed band")
	}
	d.values["FL"] = "FL09"
	for _, line := range []string{"amp::button::OPER::1", "amp::button::STBY::0"} {
		if err := s.control(ctx, d, controls[line]); err != nil {
			t.Fatal(err)
		}
		if d.writes != 1 || s.state["OS"] != "0" {
			t.Fatal("fault did not inhibit Operate")
		}
	}
}

func TestPowerOffOnConnection(t *testing.T) {
	d := newSimulator()
	d.values["ON"] = "ON0"
	h := new(host)
	ctx, cancel := context.WithTimeout(context.Background(), 650*time.Millisecond)
	defer cancel()
	if err := h.runDevice(ctx, d); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if d.values["ON"] != "ON0" {
		t.Fatal("connecting should not power on a amplifier")
	}
}

func TestSessionDeadline(t *testing.T) {
	h := &host{cfg: config{Username: "op", Password: "test", MaxHours: 2}}
	s := newStation(identity{"02.12", "42"})
	a, b := net.Pipe()
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	go h.session(ctx, a, s)
	c := client{b, bufio.NewReader(b), t}
	c.send("server::login::op::test")
	c.until("server::login::valid")
	c.until("amp::serial::42")
	c.until("amp::button::CLEAR::0")
	if _, err := c.r.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected session to end, got %v", err)
	}
}

func TestOldFirmware(t *testing.T) {
	h := new(host)
	d := newSimulator()
	d.values["RVM"] = "RVM01.32"
	ctx, cancel := context.WithTimeout(context.Background(), 550*time.Millisecond)
	defer cancel()
	if err := h.runDevice(ctx, d); err == nil || !strings.Contains(err.Error(), "1.33") {
		t.Fatal(err)
	}
	d.values["RVM"] = "RVM01.33"

	if err := h.runDevice(ctx, d); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestSerial(t *testing.T) {
	p := &scriptPort{reads: []string{";^O", "N1;", "^RVM01.", "73;^SN12345;", "^SP1;"}}
	d := &serialLink{port: p, timeout: 100 * time.Millisecond}
	id, err := identify(d)
	if err != nil || id != (identity{"01.73", "12345"}) {
		t.Fatal(id, err)
	}
	if sp, err := readValue(d, "SP"); err != nil || sp != "1" {
		t.Fatal(sp, err)
	}
	if err := d.set("SP0"); err != nil {
		t.Fatal(err)
	}
	if p.String() != "^ON;^RVM;^SN;^Sp;^Sp0;" {
		t.Fatal(p.String())
	}
	for _, name := range []string{"KAT500", "KPA500", "IKPA500", ""} {
		p = &scriptPort{reads: []string{"^ON;", name}}
		d = &serialLink{port: p, timeout: 100 * time.Millisecond}
		id, err = identify(d)
		if (err == nil) != (name == "KPA500" || name == "IKPA500") || id != (identity{}) || p.String() != "^ON;I;" {
			t.Fatal(name, id, err, p.String())
		}
	}
}

func TestControls(t *testing.T) {
	for _, bad := range []string{"amp::button::CLEAR::0", "amp::button::PWR::1;", "amp::button::OPER::2", "amp::slider::Fan Speed::7", "amp::dropdown::Band::11m", "tuner::button::Power::1", "P", "^OS1;"} {
		if _, ok := controls[bad]; ok {
			t.Fatal(bad)
		}
	}
	for _, k := range []string{"ON", "RVM", "SN", "WS", "VI", "TM", "FL", "SP", "OS", "BN", "FC"} {
		p := &scriptPort{}
		d := serialLink{port: p}
		if err := d.set(k); err != nil || strings.ContainsAny(p.String(), "PD") {
			t.Fatal(k, p.String())
		}
	}
}
func TestMeters(t *testing.T) {
	d := newSimulator()
	s := newStation(identity{})
	if err := s.power(d, true); err != nil {
		t.Fatal(err)
	}
	d.values["WS"] = "WS042 015"
	d.values["VI"] = "VI606 083"
	for _, k := range []string{"WS", "VI"} {
		if err := s.sample(d, k, false); err != nil {
			t.Fatal(err)
		}
	}
	for k, want := range map[string]string{"A": "83", "V": "606", "SWR": "15", "W": "42", "TM": "28", "OS": "0", "STBY": "1", "FL": "AMP ON"} {
		if s.state[k] != want {
			t.Fatal(k, s.state[k])
		}
	}
	d.values["WS"] = "WS005 015"
	for i := 0; i < 5; i++ {
		if err := s.sample(d, "WS", false); err != nil {
			t.Fatal(err)
		}
		if (s.state["W"] == "42") != (i < 4) {
			t.Fatal("peak hold", i, s.state)
		}
	}
	for k, v := range map[string]string{"WS": "WS500", "ON": "ON", "OS": "OS2", "FL": "FL0", "VI": "VIfoo bar", "RVM": "RVMnan", "FC": "FC7", "BN": "BN11", "TM": "TM999"} {
		if _, err := valueFor(k, v); err == nil {
			t.Fatal(v)
		}
	}
}
func TestStartupAndReconnect(t *testing.T) {
	for _, on := range []string{"ON1", "ON0"} {
		d := &inhibited{simulator: newSimulator()}
		d.values["ON"] = on
		for i := 0; i < 2; i++ {
			h := new(host)
			ctx, cancel := context.WithTimeout(context.Background(), 550*time.Millisecond)
			err := h.runDevice(ctx, d)
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) || h.active.Load() != nil || d.writes != 0 {
				t.Fatal(on, err, d.writes)
			}
		}
	}
}

// Simulate a running amplifier that missed the first power query.
// No partial command may remain when the Host reconnects.
type recoveringPort struct {
	strings.Builder
	response string
}

func (p *recoveringPort) Read(b []byte) (int, error) {
	if p.response == "" {
		time.Sleep(time.Millisecond)
		return 0, nil
	}
	n := copy(b, p.response)
	p.response = p.response[n:]
	return n, nil
}
func (p *recoveringPort) Close() error { return nil }
func TestRecoverAfterSilence(t *testing.T) {
	p := &recoveringPort{}
	d := serialLink{port: p, timeout: 5 * time.Millisecond}
	if _, err := identify(&d); err == nil {
		t.Fatal("accepted silent port")
	}
	p.response = "^ON1;^RVM01.73;^SN12345;"
	if _, err := identify(&d); err != nil || p.String() != "^ON;I;^ON;^RVM;^SN;" {
		t.Fatal(err, p.String())
	}
}
