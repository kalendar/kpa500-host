package main

import "fmt"

type simulator struct{ values map[string]string }

func newSimulator() *simulator {
	return &simulator{values: map[string]string{
		"ON": "ON1", "RVM": "RVM01.73", "SN": "SN00000", "FL": "FL00", "OS": "OS0", "BN": "BN05",
		"VI": "VI610 000", "WS": "WS000 000", "TM": "TM028", "FC": "FC0", "SP": "SP1",
	}}
}
func (d *simulator) Close() error { return nil }
func (d *simulator) query(key string) (string, error) {
	v, ok := d.values[key]
	if !ok || key != "ON" && d.values["ON"] != "ON1" {
		return "", fmt.Errorf("unavailable simulator query %s", key)
	}
	return v, nil
}
func (d *simulator) set(cmd string) error {
	if cmd == "P" && d.values["ON"] == "ON0" {
		d.values["ON"] = "ON1"
		d.values["OS"] = "OS0"
		return nil
	}
	if d.values["ON"] != "ON1" || len(cmd) < 3 {
		return fmt.Errorf("unexpected simulator command %q", cmd)
	}
	switch cmd {
	case "FLC":
		d.values["FL"] = "FL00"
	case "ON0", "OS1", "OS0", "SP1", "SP0":
		d.values[cmd[:2]] = cmd
	default:
		key := cmd[:2]
		if key != "FC" && key != "BN" {
			return fmt.Errorf("unexpected simulator command %q", cmd)
		}
		if _, err := valueFor(key, cmd); err != nil {
			return err
		}
		d.values[key] = cmd
	}
	return nil
}
