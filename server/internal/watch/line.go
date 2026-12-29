package watch

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
)

// A track's map is learned from the cars themselves, so nothing of the game's disc is on the site: one lap driven while
// somebody watched is the track's line, kept for the next races there. Until then the places the cars have been are shown.

const (
	stepM      = 6.0  // between two points of a line
	gapM       = 80.0 // a car that jumped further between two states lost some
	cellM      = 6.0  // the raster of the places cars have been
	maxCells   = 12000
	maxLapM    = 60000.0
	minLapM    = 300.0
	sameTrackM = 45.0 // two laps of one track stay this close
)

type point [2]float64

// line is a lap in driving order, from the start line round to it.
type line struct {
	Points []point `json:"points"`
	LapMS  int64   `json:"lap_ms"`
}

func dist(a, b point) float64 { return math.Hypot(a[0]-b[0], a[1]-b[1]) }

func pathLength(p []point) float64 {
	sum := 0.0
	for i := 1; i < len(p); i++ {
		sum += dist(p[i-1], p[i])
	}
	return sum
}

// usable: whether a lap goes round and, on a track whose length is known, is that long.
func usable(p []point, lengthM float64) bool {
	if len(p) < 20 || dist(p[0], p[len(p)-1]) > gapM {
		return false
	}
	n := pathLength(p)
	if n < minLapM || n > maxLapM {
		return false
	}
	return lengthM <= 0 || math.Abs(n/lengthM-1) < 0.08
}

// sameTrack: whether b keeps to a's road.
func sameTrack(a, b []point) bool {
	for i := 0; i < len(b); i += 8 {
		near := false
		for _, p := range a {
			if dist(p, b[i]) < sameTrackM {
				near = true
				break
			}
		}
		if !near {
			return false
		}
	}
	return true
}

type trail struct {
	last    carState
	started bool
	whole   bool // followed without a gap since the start line
	since   int64
	points  []point
}

// mapper makes a race's map from its cars' states.
type mapper struct {
	file    string  // where the track's line is kept; "": nowhere
	lengthM float64 // the track's known length; 0: not known
	line    *line
	stored  bool // the line came from the file and no lap of this race agreed with it yet
	trails  map[uint8]*trail
	cells   map[[2]int32]bool
	places  []point
}

func newMapper(file string, lengthM float64) *mapper {
	m := &mapper{file: file, lengthM: lengthM, trails: map[uint8]*trail{}, cells: map[[2]int32]bool{}}
	if file == "" {
		return m
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return m
	}
	var l line
	if json.Unmarshal(data, &l) == nil && usable(l.Points, lengthM) {
		m.line, m.stored = &l, true
	}
	return m
}

// add takes a car's next state. It returns the places no car had been, and whether the line changed.
func (m *mapper) add(s carState) (fresh []point, changed bool) {
	at := point{math.Round(s.x*10) / 10, math.Round(s.y*10) / 10}
	if m.line == nil && len(m.places) < maxCells {
		cell := [2]int32{int32(math.Floor(s.x / cellM)), int32(math.Floor(s.y / cellM))}
		if !m.cells[cell] {
			m.cells[cell] = true
			m.places = append(m.places, at)
			fresh = append(fresh, at)
		}
	}
	t := m.trails[s.id]
	if t == nil {
		t = &trail{}
		m.trails[s.id] = t
	}
	if t.started && s.clock <= t.last.clock {
		return fresh, false
	}
	here := point{s.x, s.y}
	if t.started && (s.respawned || s.clock-t.last.clock > 2000 || dist(here, point{t.last.x, t.last.y}) > gapM) {
		t.whole, t.points = false, nil
	}
	if t.started && s.laps != t.last.laps {
		if t.whole && s.laps == t.last.laps+1 {
			changed = m.lap(append(t.points, at), s.clock-t.since)
		}
		t.whole, t.since, t.points = s.laps == t.last.laps+1, s.clock, nil
	}
	if t.whole && (len(t.points) == 0 || dist(t.points[len(t.points)-1], here) >= stepM) {
		t.points = append(t.points, at)
		if float64(len(t.points))*stepM > maxLapM {
			t.whole, t.points = false, nil
		}
	}
	t.last, t.started = s, true
	return fresh, changed
}

func (m *mapper) lap(points []point, ms int64) bool {
	if !usable(points, m.lengthM) {
		return false
	}
	l := &line{Points: points, LapMS: ms}
	switch {
	case m.line == nil:
	case !sameTrack(m.line.Points, points) || !sameTrack(points, m.line.Points):
		if !m.stored { // (a stray lap of this race against another: the first stays)
			return false
		}
	default:
		m.stored = false
		// A clearly quicker lap is a cleaner line (no pit stop, no excursion).
		if float64(ms) > 0.97*float64(m.line.LapMS) {
			return false
		}
	}
	m.line, m.stored = l, false
	m.save()
	return true
}

func (m *mapper) save() {
	if m.file == "" {
		return
	}
	data, err := json.Marshal(m.line)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(m.file), 0o750)
	}
	if err == nil {
		tmp := m.file + ".tmp"
		if err = os.WriteFile(tmp, data, 0o640); err == nil {
			err = os.Rename(tmp, m.file)
		}
	}
	if err != nil {
		log.Printf("Watch: keep a track's line: %v", err)
	}
}
