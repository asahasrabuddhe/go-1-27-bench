// Command sizeprog reads logfmt-style log lines from stdin and prints a
// per-service summary: request count, error count and average
// duration_ms.
//
// It exists purely as a binary-size probe for Part Two of the companion
// brief: the same source is built three ways,
//
//	GOTOOLCHAIN=local go1.26.5 build -o sizeprog-126 ./cmd/sizeprog
//	GOTOOLCHAIN=local go1.27rc1 build -o sizeprog-127 ./cmd/sizeprog
//	GOTOOLCHAIN=local GOEXPERIMENT=nosizespecializedmalloc go1.27rc1 build -o sizeprog-127-nossm ./cmd/sizeprog
//
// and the three resulting binary sizes are recorded in
// 04-allocation/binary-sizes.txt. It is a real, runnable program rather
// than a hello-world so the comparison reflects an actual dependency
// graph (text/tabwriter, time, strconv, sort) instead of an empty main.
package main

import (
	"bufio"
	"fmt"
	"os"
)

func main() {
	if err := run(os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "sizeprog:", err)
		os.Exit(1)
	}
}

// run reads log lines from in, aggregates them, and writes the report to
// out. Lines that fail to parse are counted and reported to errOut rather
// than aborting the whole run, matching how a real log-processing tool
// tolerates the occasional malformed line in a large file.
func run(in *os.File, out, errOut *os.File) error {
	var records []record
	var malformed int

	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		r, err := parseLine(line)
		if err != nil {
			malformed++
			continue
		}
		records = append(records, r)
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("reading input: %w", err)
	}

	stats := aggregate(records)
	if err := writeReport(out, stats); err != nil {
		return fmt.Errorf("writing report: %w", err)
	}

	if malformed > 0 {
		fmt.Fprintf(errOut, "sizeprog: skipped %d malformed line(s)\n", malformed)
	}
	return nil
}
