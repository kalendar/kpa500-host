package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type config struct {
	Listen     string `json:"listen"`
	Device     string `json:"device"`
	Baud       int    `json:"baud"`
	TimeoutMS  int    `json:"timeout_ms"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	MaxClients int    `json:"max_clients"`
	MaxHours   int    `json:"max_hours"`
}

func (c config) timeout() time.Duration { return time.Duration(c.TimeoutMS) * time.Millisecond }

func defaultConfig() config {
	return config{Listen: "127.0.0.1:4626", Baud: 38400, TimeoutMS: 250, MaxClients: 10, MaxHours: 2}
}

func loadConfig(path string) (config, error) {
	c := defaultConfig()
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&c); err != nil {
		return c, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return c, errors.New("unexpected trailing configuration data")
	}
	return c, c.validate()
}

func (c config) validate() error {
	if c.Device != "simulate" && !filepath.IsAbs(c.Device) {
		return errors.New("device must be an absolute path or simulate")
	}
	if c.Baud != 38400 && c.Baud != 19200 && c.Baud != 9600 && c.Baud != 4800 {
		return errors.New("unsupported baud rate")
	}
	if c.TimeoutMS < 100 || c.TimeoutMS > 2000 {
		return errors.New("timeout_ms must be 100 to 2000")
	}
	if c.MaxClients < 1 || c.MaxClients > 1024 || c.MaxHours < 0 || c.MaxHours > 8760 {
		return errors.New("invalid client or time limit")
	}
	for _, v := range []string{c.Username, c.Password} {
		if v == "" || len(v) > 400 || strings.Contains(v, "::") || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("invalid username or password")
		}
	}
	addr, err := net.ResolveTCPAddr("tcp", c.Listen)
	if err != nil || addr.Port == 0 {
		return errors.New("invalid listen address or port")
	}
	return nil
}

func detect(path string) (identity, int, error) {
	for _, baud := range []int{38400, 19200, 9600, 4800} {
		d, err := openSerial(path, baud, 250*time.Millisecond)
		if err != nil {
			return identity{}, 0, err
		}
		id, err := identify(d)
		d.Close()
		if err == nil {
			return id, baud, nil
		}
		log.Printf("%d baud: %v", baud, err)
	}
	return identity{}, 0, errors.New("could not identify KPA500; check the RS-232 PC port cable and AC power")
}

func probe(path string) error {
	id, baud, err := detect(path)
	if err == nil {
		if id.firmware == "" {
			fmt.Println("KPA500 powered off, turn on to check firmware")
			return nil
		}
		fmt.Printf("KPA500 serial %s, firmware %s, baud %d\n", id.number, id.firmware, baud)
	}
	return err
}

func run() error {
	if filepath.Base(os.Args[0]) == "kpa500" || (len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-")) {
		return manage(os.Args[1:])
	}
	report := flag.Bool("local-status", false, "provide read-only status in the systemd runtime directory")
	showVersion := flag.Bool("version", false, "print version and exit")
	path := flag.String("config", "/etc/kpa500-host.json", "path to JSON configuration")
	check := flag.Bool("check", false, "validate configuration and exit")
	device := flag.String("probe", "", "test a serial adapter device at the four supported speeds and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	if *device != "" {
		return probe(*device)
	}
	cfg, err := loadConfig(*path)
	if err != nil {
		return err
	}
	if *check {
		fmt.Println("Configuration OK")
		return nil
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	defer ln.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("listening on %s; plaintext Remote protocol, trusted LAN only", ln.Addr())
	h := &host{cfg: cfg}
	if *report {
		status, err := h.serveStatus()
		if err != nil {
			return err
		}
		defer status.Close()
	}
	done := make(chan struct{})
	go func() { defer close(done); h.supervise(ctx) }()
	err = h.serve(ctx, ln)
	stop()
	<-done
	return err
}

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
