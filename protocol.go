package main

import (
	"fmt"
	"strconv"
	"strings"
)

// Every serial write is selected from a finite set. No client text reaches
// the port. HOLD is local to the Host and has no serial representation.
type action struct{ set, read string }

var bands = []string{"160m", "80m", "60m", "40m", "30m", "20m", "17m", "15m", "12m", "10m", "6m"}
var controls = map[string]action{
	"amp::button::OPER::1":  {"OS1", "OS"},
	"amp::button::OPER::0":  {"OS0", "OS"},
	"amp::button::STBY::1":  {"OS0", "OS"},
	"amp::button::STBY::0":  {"OS1", "OS"},
	"amp::button::CLEAR::1": {"FLC", "FL"},
	"amp::button::PWR::0":   {"ON0", "ON"},
	"amp::button::PWR::1":   {"P", "ON"},
	"amp::button::SPKR::1":  {"SP1", "SP"},
	"amp::button::SPKR::0":  {"SP0", "SP"},
}

func init() {
	for i, b := range bands {
		controls["amp::dropdown::Band::"+b] = action{fmt.Sprintf("BN%02d", i), "BN"}
	}
	for i := 0; i <= 10; i++ {
		n := strconv.Itoa(i)
		if i <= 6 {
			controls["amp::slider::Fan Speed::"+n] = action{"FC" + n, "FC"}
		}
		controls["amp::slider::PWR Meter Hold::"+n] = action{n, "HOLD"}
	}
}

var fields = map[string]string{
	"RVM": "firmware", "SN": "serial", "ON": "button::PWR", "OS": "button::OPER", "STBY": "button::STBY",
	"SP": "button::SPKR", "CLEAR": "button::CLEAR", "FL": "fault", "BN": "dropdown::Band", "BANDS": "list::Band",
	"W": "meter::Power", "SWR": "meter::SWR", "V": "meter::Voltage", "A": "meter::Current", "TM": "meter::Temp",
	"FANR": "range::Fan Speed", "HOLDR": "range::PWR Meter Hold", "FC": "slider::Fan Speed", "HOLD": "slider::PWR Meter Hold",
}
var faults = map[string]string{
	"00": "AMP ON", "02": "HI CURR", "04": "HI TEMP", "06": "PWRIN HI", "08": "60V HIGH", "09": "REFL HI (HIGH SWR)",
	"11": "PA DISS", "12": "POUT HI", "13": "60V FAIL", "14": "270V ERR", "15": "GAIN ERR",
}

func digits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
func valueFor(key, reply string) (string, error) {
	s, ok := strings.CutPrefix(reply, key)
	s = strings.TrimSpace(s)
	if ok {
		switch key {
		case "RVM":
			a, b, dot := strings.Cut(s, ".")
			if dot && digits(a) && len(a) <= 2 && len(b) == 2 && digits(b) {
				return s, nil
			}
		case "SN":
			if digits(s) && len(s) <= 5 {
				return s, nil
			}
		case "ON", "OS", "SP":
			if s == "0" || s == "1" {
				return s, nil
			}
		case "FL":
			if len(s) == 2 && digits(s) {
				if f, ok := faults[s]; ok {
					return f, nil
				}
				return "ERR: " + s, nil
			}
		case "FC":
			if len(s) == 1 && s >= "0" && s <= "6" {
				return s, nil
			}
		case "TM", "BN":
			if digits(s) && len(s) <= 3 {
				n, _ := strconv.Atoi(s)
				if key == "BN" && n < len(bands) {
					return bands[n], nil
				}
				if key == "TM" && n <= 150 {
					return strconv.Itoa(n), nil
				}
			}
		case "WS", "VI":
			p := strings.Fields(s)
			if len(p) == 2 && len(p[0]) == 3 && len(p[1]) == 3 && digits(p[0]) && digits(p[1]) {
				return strings.Join(p, " "), nil
			}
		}
	}
	return "", fmt.Errorf("unexpected %s response %q", key, reply)
}

// The Windows client distinguishes an idle meter ("000") from a number.
func meter(raw string) string {
	if raw == "000" {
		return raw
	}
	return strings.TrimPrefix(raw, "0")
}
