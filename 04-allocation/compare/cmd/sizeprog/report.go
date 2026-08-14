package main

import (
	"fmt"
	"io"
	"sort"
	"text/tabwriter"
)

// writeReport prints a per-service summary table to w, sorted by service
// name so the output is stable across runs regardless of map iteration
// order.
func writeReport(w io.Writer, stats map[string]*serviceStats) error {
	services := make([]string, 0, len(stats))
	for service := range stats {
		services = append(services, service)
	}
	sort.Strings(services)

	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SERVICE\tCOUNT\tERRORS\tAVG_MS")
	for _, service := range services {
		s := stats[service]
		fmt.Fprintf(tw, "%s\t%d\t%d\t%.1f\n", service, s.count, s.errorCount, s.averageDurationMS())
	}
	return tw.Flush()
}
