package main

import "time"

// record is one parsed log line.
type record struct {
	ts         time.Time
	level      string
	service    string
	msg        string
	durationMS int
}
