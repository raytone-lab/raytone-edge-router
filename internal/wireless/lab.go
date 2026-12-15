package wireless

import (
	"encoding/json"
	"os"
	"time"
)

// Aggregate test results live only while the isolated test BSS is active.
type Lab struct {
	At           int64 `json:"at"`
	Matched      bool  `json:"matched"`
	A            int   `json:"a"`
	B            int   `json:"b"`
	Unknown      int   `json:"unknown"`
	Rejoin       bool  `json:"rejoin"`
	Simultaneous bool  `json:"simultaneous"`
}

const statusFile = "/tmp/rb-psk-check/events/counts.json"

func (s Lab) Publish() {
	data, err := json.Marshal(s)
	if err != nil {
		return
	}
	tmp := statusFile + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return
	}
	defer os.Remove(tmp)
	_, err = f.Write(data)
	if f.Close() == nil && err == nil {
		os.Rename(tmp, statusFile)
	}
}

func CurrentLab() *Lab {
	if _, err := os.Stat("/sys/class/net/rbtest0"); err != nil {
		return nil
	}
	f, err := os.Open(statusFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lab Lab
	if json.NewDecoder(f).Decode(&lab) != nil {
		return nil
	}
	age := time.Now().Unix() - lab.At
	if age < 0 || age > 3 || lab.A < 0 || lab.B < 0 || lab.Unknown < 0 || lab.A+lab.B+lab.Unknown > 3 {
		return nil
	}
	return &lab
}
