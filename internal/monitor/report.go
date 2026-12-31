package monitor

import (
	"fmt"
	"strings"
	"time"
)

var mmt = time.FixedZone("Asia/Yangon", 23400)

func Cutoff(now time.Time) time.Time {
	y, m, d := now.In(mmt).Date()
	end := time.Date(y, m, d, 8, 0, 0, 0, mmt).UTC()
	if end.After(now) {
		end = end.Add(-24 * time.Hour)
	}
	return end
}

type Section struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Daily renders a bounded, count-only digest. Never serialize the private view
// to a notification destination.
func (f Feed) Daily(now time.Time, environment string) []Section {
	end := Cutoff(now)
	start := end.Add(-24 * time.Hour)
	v := f.View(end.Add(-time.Nanosecond))
	var sections []Section
	add := func(title string, lines ...string) {
		sections = append(sections, Section{title, strings.Join(lines, " · ")})
	}
	date := func(t time.Time) string { return t.In(mmt).Format("02 Jan 15:04") }
	coverage := "incomplete coverage"
	if v.Complete {
		coverage = "complete coverage"
	}
	add("Daily report", environment, date(start)+" – "+date(end)+" MMT", v.Health, coverage)
	count := 0
	var peakCPU, peakMem, latestMem float64
	var latest Metric
	for _, m := range v.Samples {
		if m.ObservedAt.Before(start) {
			continue
		}
		latest = m
		count++
		latestMem = 100 * float64(m.MemoryTotal-m.MemoryAvailable) / float64(m.MemoryTotal)
		peakCPU = max(peakCPU, m.CPU)
		peakMem = max(peakMem, latestMem)
	}
	usage := "No samples"
	if count > 0 {
		usage = fmt.Sprintf("%s MMT · CPU %.1f%% (peak %.1f%%) · Memory %.1f%% (peak %.1f%%)", date(latest.ObservedAt), latest.CPU, peakCPU, latestMem, peakMem)
		if latest.SwapUsed != nil {
			usage += fmt.Sprintf(" · Swap %d B", *latest.SwapUsed)
		}
		if latest.RXRate != nil && latest.TXRate != nil {
			usage += fmt.Sprintf(" · RX %.1f B/s · TX %.1f B/s", *latest.RXRate, *latest.TXRate)
		}
	}
	add("Host samples", usage, fmt.Sprintf("%d samples · %d gaps", count, 288-count))
	var services, jobs, security, open []string
	for _, s := range v.Services {
		services = append(services, s.Name+" "+s.State)
	}
	add("Services", services...)
	for _, j := range v.Jobs {
		jobs = append(jobs, j.Source+" "+j.State)
		if j.Source != "vps-malware-scan" && j.Source != "vps-vulnerability-audit" {
			continue
		}
		line := j.Source + " " + j.State
		if r := j.Latest; r != nil && !r.Finished.Before(start) && r.Finished.Before(end) {
			if j.Source == "vps-malware-scan" {
				line += fmt.Sprintf(" · %d detections · %s", r.Findings, r.Error)
			} else {
				line += fmt.Sprintf(" · %d affected · fixes available %d", r.Findings, r.Fixes)
			}
		}
		security = append(security, line)
	}
	add("Security", security...)
	add("Maintenance", jobs...)
	for _, a := range v.Alerts {
		if a.ResolvedAt == nil {
			open = append(open, a.PeakSeverity+" "+a.Subject+" "+a.Rule)
		}
	}
	if len(open) == 0 {
		open = append(open, "None recorded")
	}
	add("Unresolved alerts", open...)
	return sections
}
