package main

// serviceStats accumulates per-service counters across a batch of parsed
// log records.
type serviceStats struct {
	count           int
	errorCount      int
	totalDurationMS int64
}

// averageDurationMS returns the mean duration_ms across every record
// folded into s, or 0 if s has seen no records.
func (s *serviceStats) averageDurationMS() float64 {
	if s.count == 0 {
		return 0
	}
	return float64(s.totalDurationMS) / float64(s.count)
}

// aggregate folds a batch of records into per-service statistics.
func aggregate(records []record) map[string]*serviceStats {
	stats := make(map[string]*serviceStats)
	for _, r := range records {
		s, ok := stats[r.service]
		if !ok {
			s = &serviceStats{}
			stats[r.service] = s
		}
		s.count++
		s.totalDurationMS += int64(r.durationMS)
		if r.level == "ERROR" {
			s.errorCount++
		}
	}
	return stats
}
