package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// parseLine parses one logfmt-style line of the form:
//
//	ts=2026-08-13T10:00:00Z level=INFO service=checkout msg="order placed" duration_ms=42
//
// Fields may appear in any order. Values containing spaces must be
// double-quoted; parseLine understands quoting well enough to keep such a
// value as a single field. All five fields (ts, level, service, msg,
// duration_ms) are required; a line missing any of them, or with a
// malformed ts or duration_ms, is rejected.
func parseLine(line string) (record, error) {
	fields, err := tokenize(line)
	if err != nil {
		return record{}, err
	}

	tsStr, ok := fields["ts"]
	if !ok {
		return record{}, fmt.Errorf("missing ts field")
	}
	ts, err := time.Parse(time.RFC3339, tsStr)
	if err != nil {
		return record{}, fmt.Errorf("invalid ts %q: %w", tsStr, err)
	}

	level, ok := fields["level"]
	if !ok {
		return record{}, fmt.Errorf("missing level field")
	}

	service, ok := fields["service"]
	if !ok {
		return record{}, fmt.Errorf("missing service field")
	}

	msg, ok := fields["msg"]
	if !ok {
		return record{}, fmt.Errorf("missing msg field")
	}

	durStr, ok := fields["duration_ms"]
	if !ok {
		return record{}, fmt.Errorf("missing duration_ms field")
	}
	durationMS, err := strconv.Atoi(durStr)
	if err != nil {
		return record{}, fmt.Errorf("invalid duration_ms %q: %w", durStr, err)
	}

	return record{
		ts:         ts,
		level:      level,
		service:    service,
		msg:        msg,
		durationMS: durationMS,
	}, nil
}

// tokenize splits a logfmt-style line into a key/value map, treating a
// double-quoted value (key="a value with spaces") as a single field even
// though it contains unescaped spaces.
func tokenize(line string) (map[string]string, error) {
	fields := make(map[string]string)

	i := 0
	for i < len(line) {
		// Skip leading whitespace between fields.
		for i < len(line) && line[i] == ' ' {
			i++
		}
		if i >= len(line) {
			break
		}

		eq := strings.IndexByte(line[i:], '=')
		if eq < 0 {
			return nil, fmt.Errorf("malformed field starting at byte %d: no '='", i)
		}
		key := line[i : i+eq]
		i += eq + 1

		var value string
		if i < len(line) && line[i] == '"' {
			// Quoted value: consume up to the next unescaped quote.
			end := strings.IndexByte(line[i+1:], '"')
			if end < 0 {
				return nil, fmt.Errorf("unterminated quoted value for field %q", key)
			}
			value = line[i+1 : i+1+end]
			i = i + 1 + end + 1
		} else {
			// Unquoted value: consume up to the next space.
			end := strings.IndexByte(line[i:], ' ')
			if end < 0 {
				value = line[i:]
				i = len(line)
			} else {
				value = line[i : i+end]
				i += end
			}
		}
		fields[key] = value
	}

	if len(fields) == 0 {
		return nil, fmt.Errorf("empty line")
	}
	return fields, nil
}
