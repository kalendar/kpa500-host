package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

func (h *host) serve(ctx context.Context, ln net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	slots := make(chan struct{}, h.cfg.MaxClients)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		s := h.active.Load()
		if s == nil {
			conn.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				h.session(ctx, conn, s)
			}()
		default:
			conn.Close()
		}
	}
}

func (h *host) login(line string) (bool, string) {
	user, pass, ok := strings.Cut(strings.TrimPrefix(line, "server::login::"), "::")
	if ok && user == h.cfg.Username && subtle.ConstantTimeCompare([]byte(pass), []byte(h.cfg.Password)) == 1 {
		return true, "server::login::valid\n"
	}
	reason := "Invalid password provided."
	if user != h.cfg.Username {
		reason = "Invalid username provided."
	}
	return false, "server::login::invalid::" + reason + " Remote control will not be allowed.\n"
}

func (h *host) session(parent context.Context, c net.Conn, s *station) {
	defer c.Close()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if h.cfg.MaxHours > 0 {
		var expire context.CancelFunc
		ctx, expire = context.WithTimeout(ctx, time.Duration(h.cfg.MaxHours)*time.Hour)
		defer expire()
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	incoming := make(chan string)
	go func() {
		defer close(incoming)
		scanner := bufio.NewScanner(c)
		scanner.Buffer(make([]byte, 1024), 1024)
		for scanner.Scan() {
			if scanner.Text() == "" {
				continue
			}
			select {
			case incoming <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	write := func(msg string) bool {
		if c.SetWriteDeadline(time.Now().Add(3*time.Second)) != nil {
			return false
		}
		_, err := io.WriteString(c, msg)
		return err == nil
	}
	loginTimer := time.NewTimer(10 * time.Second)
	defer loginTimer.Stop()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	var out chan string
	control := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-loginTimer.C:
			if out == nil {
				return
			}
		case <-ping.C:
			if !write("\n") {
				return
			}
		case msg, ok := <-out:
			if !ok || !write(msg) {
				return
			}
		case line, ok := <-incoming:
			if !ok {
				return
			}
			if strings.HasPrefix(line, "server::login::") {
				var result string
				control, result = h.login(line)
				if !write(result) {
					return
				}
				if out == nil {
					out = s.subscribe()
					defer s.unsubscribe(out)
					log.Printf("client %s connected, control=%t", c.RemoteAddr(), control)
					defer log.Printf("client %s disconnected", c.RemoteAddr())
				}
				continue
			}
			a, known := controls[line]
			if !control || !known {
				continue
			}
			select {
			case s.commands <- a:
			case <-ctx.Done():
				return
			case <-s.done:
				return
			case <-time.After(time.Second):
				return
			}
		}
	}
}
