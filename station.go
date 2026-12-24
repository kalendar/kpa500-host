package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A new station is created for each successful serial connection. Nothing
// from a previous connection, including unsent commands, can reach a new one.
type station struct {
	commands  chan action
	done      chan struct{}
	mu        sync.Mutex
	state     map[string]string
	clients   map[chan string]bool
	lastRead  time.Time
	holdCount int
}

func newStation(id identity) *station {
	state := map[string]string{"BANDS": strings.Join(bands, ","), "FANR": "0,6,0", "HOLDR": "0,10,0", "HOLD": "4", "CLEAR": "0"}
	if id.firmware != "" {
		state["RVM"] = id.firmware
		state["SN"] = id.number
	}
	return &station{
		commands: make(chan action), done: make(chan struct{}),
		state: state, clients: make(map[chan string]bool),
	}
}

func update(key, value string) string { return "amp::" + fields[key] + "::" + value + "\n" }

func (s *station) subscribe() chan string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(chan string, 128)
	s.clients[out] = true
	for _, key := range []string{"BANDS", "FANR", "HOLDR", "HOLD", "RVM", "SN", "ON", "FL", "OS", "STBY", "SP", "CLEAR", "BN", "FC", "V", "A", "TM", "W", "SWR"} {
		if v, ok := s.state[key]; ok {
			out <- update(key, v)
		}
	}
	return out
}

func (s *station) unsubscribe(out chan string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.clients, out)
}

// One polling goroutine owns all state changes. Slow clients cannot block it.
func (s *station) publish(key, value string, force bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastRead = time.Now()
	if !force && s.state[key] == value {
		return
	}
	s.state[key] = value
	msg := update(key, value)
	for out := range s.clients {
		select {
		case out <- msg:
		default:
			delete(s.clients, out)
			close(out)
		}
	}
}

// Sample output power more frequently than temperature and settings.
var pollKeys = []string{"ON", "FL", "WS", "VI", "OS", "WS", "TM", "BN", "WS", "SP", "FC", "WS"}

func (s *station) sample(d device, k string, force bool) error {
	v, err := readValue(d, k)
	if err != nil {
		return err
	}
	switch k {
	case "OS":
		s.publish("OS", v, force)
		if v == "1" {
			s.publish("STBY", "0", force)
		} else {
			s.publish("STBY", "1", force)
		}
	case "VI":
		volts, amps, _ := strings.Cut(v, " ")
		s.publish("V", volts, force)
		s.publish("A", meter(amps), force)
	case "WS":
		watts, swr, _ := strings.Cut(v, " ")
		w, _ := strconv.Atoi(watts)
		previous, _ := strconv.Atoi(s.state["W"])
		hold, _ := strconv.Atoi(s.state["HOLD"])
		if w == 0 || w >= previous || s.holdCount >= hold {
			out := "000"
			if w > 0 {
				out = strconv.Itoa(w)
			}
			s.publish("W", out, force)
			s.holdCount = 0
		} else {
			s.holdCount++
		}
		s.publish("SWR", meter(swr), force)
	default:
		s.publish(k, v, force)
	}
	return nil
}
func (s *station) syncPower(d device, on string, force bool) error {
	if on == "0" {
		if s.state["ON"] != "0" {
			s.publish("OS", "0", false)
			s.publish("STBY", "1", false)
			for _, k := range []string{"W", "SWR", "V", "A"} {
				s.publish(k, "000", false)
			}
			s.publish("TM", "0", false)
			s.publish("FL", "PWR OFF", false)
			s.mu.Lock()
			for _, k := range []string{"SP", "BN", "FC", "RVM", "SN"} {
				delete(s.state, k)
			}
			s.mu.Unlock()
		}
		s.publish("ON", on, force)
		return nil
	}
	if s.state["ON"] != "1" {
		id, err := runningIdentity(d)
		if err != nil {
			return err
		}
		fw, _ := strconv.ParseFloat(id.firmware, 64)
		if fw < 1.33 {
			return fmt.Errorf("KPA500 firmware %s requires update to 1.33 or later", id.firmware)
		}
		log.Printf("KPA500 serial %s firmware %s", id.number, id.firmware)
		s.publish("RVM", id.firmware, false)
		s.publish("SN", id.number, false)
		s.publish("ON", on, true)
		for _, k := range []string{"FL", "OS", "WS", "VI", "TM", "BN", "SP", "FC"} {
			if err := s.sample(d, k, true); err != nil {
				return err
			}
		}
		return nil
	}
	s.publish("ON", on, force)
	return nil
}

func (s *station) power(d device, force bool) error {
	on, err := readValue(d, "ON")
	if err != nil {
		return err
	}
	return s.syncPower(d, on, force)
}

func (s *station) control(ctx context.Context, d device, a action) error {
	if a.read == "HOLD" {
		s.publish("HOLD", a.set, true)
		return nil
	}
	prior := s.state["ON"]
	if err := s.power(d, false); err != nil {
		return err
	}
	// Discard stale requests if the power state changed under us.
	if prior != s.state["ON"] || (prior == "0") != (a.set == "P") {
		s.publish("ON", s.state["ON"], true)
		return nil
	}
	if a.set == "OS1" {
		if err := s.sample(d, "FL", true); err != nil {
			return err
		}
		if s.state["FL"] != "AMP ON" {
			return s.sample(d, "OS", true)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.set(a.set); err != nil {
		return err
	}
	// Never retry a write. Publish the device's actual response.
	delay := 100 * time.Millisecond
	if a.set == "P" {
		delay = 1500 * time.Millisecond
	}
	if a.set == "ON0" {
		delay = 500 * time.Millisecond
	}
	if !pause(ctx, delay) {
		return ctx.Err()
	}
	if a.read == "ON" {
		return s.power(d, true)
	}
	if err := s.sample(d, a.read, true); err != nil {
		return err
	}
	if a.read == "BN" || a.read == "FL" {
		return s.sample(d, "OS", true)
	}
	return nil
}

func (s *station) poll(ctx context.Context, d device) error {
	next := 0
	for {
		delay := 25 * time.Millisecond
		if s.state["ON"] == "0" {
			delay = 500 * time.Millisecond
			next = 0
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case a := <-s.commands:
			timer.Stop()
			if err := s.control(ctx, d, a); err != nil {
				return err
			}
			next = 0
		case <-timer.C:
			k := pollKeys[next]
			if k == "ON" {
				if err := s.power(d, false); err != nil {
					return err
				}
			} else if err := s.sample(d, k, false); err != nil {
				return err
			}
			next = (next + 1) % len(pollKeys)
		}
	}
}

func pause(ctx context.Context, delay time.Duration) bool {
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

type host struct {
	cfg    config
	active atomic.Pointer[station]
}

func (h *host) runDevice(ctx context.Context, d device) error {
	defer d.Close()
	s := newStation(identity{})
	if err := s.power(d, true); err != nil {
		return err
	}
	h.active.Store(s)
	defer func() { h.active.Store(nil); close(s.done) }()
	return s.poll(ctx, d)
}

func (h *host) supervise(ctx context.Context) {
	var previous string
	for ctx.Err() == nil {
		var d device
		var err error
		if h.cfg.Device == "simulate" {
			log.Print("SIMULATION ONLY - no physical amplifier connected")
			d = newSimulator()
		} else {
			d, err = openSerial(h.cfg.Device, h.cfg.Baud, h.cfg.timeout())
		}
		if err == nil {
			err = h.runDevice(ctx, d)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil && err.Error() != previous {
			log.Printf("amplifier unavailable on %s: %v; retrying every 3s", h.cfg.Device, err)
			previous = err.Error()
		}
		pause(ctx, 3*time.Second)
	}
}
