package main

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestWizard(t *testing.T) {
	w := &wizard{input: bufio.NewReader(strings.NewReader("simulate\n127.0.0.1\n70000\n4628\nmyname\n\n5\n0\ny\n"))}
	c, err := w.configure(defaultConfig())
	if err != nil || len(c.Password) != 24 || c.Username != "myname" || c.Listen != "127.0.0.1:4628" || c.MaxClients != 5 || c.MaxHours != 0 {
		t.Fatal("incorrect wizard result", err)
	}
	w.input = bufio.NewReader(strings.NewReader("\n\n\n\n\n\n\ny\n"))
	repeated, err := w.configure(c)
	if err != nil || c != repeated {
		t.Fatal("setup did not retain existing values", err)
	}
	w.input = bufio.NewReader(strings.NewReader("\n\n\n\n\n\n\nn\n"))
	if _, err = w.configure(c); err == nil {
		t.Fatal("expected cancellation")
	}
	if _, err = w.configure(c); err == nil {
		t.Fatal("expected EOF cancellation")
	}
}

func TestSnapshot(t *testing.T) {
	h := host{cfg: config{Username: "privateuser", Password: "notpublic", Device: "simulate", MaxClients: 10}}
	if h.snapshot().ready() {
		t.Fatal("missing amplifier reported ready")
	}
	s := newStation(identity{"02.05", "42"})
	h.active.Store(s)
	ch := s.subscribe()
	s.publish("ON", "1", false)
	if h.snapshot().ready() {
		t.Fatal("initial poll incomplete")
	}
	s.publish("FC", "0", false)
	v := h.snapshot()
	s.unsubscribe(ch)
	s.publish("ON", "0", false)
	if !v.ready() || v.Values["ON"] != "1" || v.Clients != 1 || h.snapshot().Clients != 0 {
		t.Fatal("snapshot changed or client count inaccurate")
	}
	data, _ := json.Marshal(v)
	if strings.Contains(string(data), h.cfg.Password) || strings.Contains(string(data), h.cfg.Username) {
		t.Fatal("snapshot contains credentials")
	}
	v.LastRead = time.Now().Add(-time.Minute)
	if v.ready() {
		t.Fatal("stale read reported ready")
	}
	if !h.snapshot().ready() {
		t.Fatal("responsive powered-off device reported offline")
	}
}

func TestChecksums(t *testing.T) {
	const manifest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  linux\n"
	if err := verifyAsset([]byte("abc"), "linux", manifest); err != nil {
		t.Fatal(err)
	}
	if verifyAsset([]byte("ab"), "linux", manifest) == nil || verifyAsset([]byte("abc"), "other", manifest) == nil {
		t.Fatal("accepted invalid asset")
	}
}
