package schedule

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

var ErrInvalidSchedule = errors.New("invalid schedule")

const (
	TypeOnce     = "once"
	TypeInterval = "interval"
	TypeDaily    = "daily"
	TypeWeekly   = "weekly"
	TypeWeekdays = "weekdays"
	TypeWeekends = "weekends"
	TypeMonthly  = "monthly"
	TypeYearly   = "yearly"

	OverflowClamp = "clamp"
	OverflowSkip  = "skip"
)

type MonthDay struct {
	Month int `json:"month"`
	Day   int `json:"day"`
}

type Config struct {
	Type           string     `json:"type"`
	Datetime       string     `json:"datetime,omitempty"`
	Every          int        `json:"every,omitempty"`
	Unit           string     `json:"unit,omitempty"`
	Interval       int        `json:"interval,omitempty"`
	Times          []string   `json:"times,omitempty"`
	Count          int        `json:"count,omitempty"`
	ActiveFrom     string     `json:"active_from,omitempty"`
	ActiveTo       string     `json:"active_to,omitempty"`
	Weekdays       []int      `json:"weekdays,omitempty"`
	Days           []int      `json:"days,omitempty"`
	Dates          []MonthDay `json:"dates,omitempty"`
	OverflowPolicy string     `json:"overflow_policy,omitempty"`
}

type clockHM struct {
	Hour int
	Min  int
}

func (c clockHM) Minutes() int {
	return c.Hour*60 + c.Min
}

type Spec struct {
	Config     Config
	Loc        *time.Location
	StartAt    int64
	EndAt      *int64
	OnceUnix   int64
	StepSec    int64
	HasWindow  bool
	WinFromMin int
	WinToMin   int
	Clocks     []clockHM
	WeekdaySet [8]bool // 1=Monday .. 7=Sunday
}

func ParseAndValidate(raw json.RawMessage, timezone string, startAt int64, endAt *int64) (*Spec, json.RawMessage, error) {
	if strings.TrimSpace(timezone) == "" {
		timezone = "UTC"
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: unknown timezone %q", ErrInvalidSchedule, timezone)
	}
	if startAt <= 0 {
		return nil, nil, fmt.Errorf("%w: start_at must be positive unix timestamp", ErrInvalidSchedule)
	}
	if endAt != nil && *endAt < startAt {
		return nil, nil, fmt.Errorf("%w: end_at cannot be earlier than start_at", ErrInvalidSchedule)
	}

	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, nil, fmt.Errorf("%w: malformed schedule_config json: %v", ErrInvalidSchedule, err)
	}

	cfg.Type = strings.TrimSpace(strings.ToLower(cfg.Type))
	spec := &Spec{
		Loc:     loc,
		StartAt: startAt,
		EndAt:   endAt,
	}

	switch cfg.Type {
	case TypeOnce:
		if strings.TrimSpace(cfg.Datetime) != "" {
			t, err := time.Parse(time.RFC3339, strings.TrimSpace(cfg.Datetime))
			if err != nil {
				return nil, nil, fmt.Errorf("%w: invalid once datetime (expected RFC3339): %v", ErrInvalidSchedule, err)
			}
			spec.OnceUnix = t.UTC().Unix()
			cfg.Datetime = t.Format(time.RFC3339)
		} else {
			spec.OnceUnix = startAt
			cfg.Datetime = time.Unix(startAt, 0).In(loc).Format(time.RFC3339)
		}

	case TypeInterval:
		cfg.Unit = strings.TrimSpace(strings.ToLower(cfg.Unit))
		if cfg.Every <= 0 {
			return nil, nil, fmt.Errorf("%w: interval 'every' must be > 0", ErrInvalidSchedule)
		}
		switch cfg.Unit {
		case "minute", "minutes":
			cfg.Unit = "minutes"
			if cfg.Every > 10080 {
				return nil, nil, fmt.Errorf("%w: minutes interval too large", ErrInvalidSchedule)
			}
			spec.StepSec = int64(cfg.Every) * 60
		case "hour", "hours":
			cfg.Unit = "hours"
			if cfg.Every > 8760 {
				return nil, nil, fmt.Errorf("%w: hours interval too large", ErrInvalidSchedule)
			}
			spec.StepSec = int64(cfg.Every) * 3600
		default:
			return nil, nil, fmt.Errorf("%w: interval unit must be 'minutes' or 'hours'", ErrInvalidSchedule)
		}

		if cfg.ActiveFrom != "" || cfg.ActiveTo != "" {
			if cfg.ActiveFrom == "" || cfg.ActiveTo == "" {
				return nil, nil, fmt.Errorf("%w: both active_from and active_to are required when setting active window", ErrInvalidSchedule)
			}
			fromHM, fromNorm, err := parseHM(cfg.ActiveFrom)
			if err != nil {
				return nil, nil, err
			}
			toHM, toNorm, err := parseHM(cfg.ActiveTo)
			if err != nil {
				return nil, nil, err
			}
			cfg.ActiveFrom = fromNorm
			cfg.ActiveTo = toNorm
			spec.HasWindow = true
			spec.WinFromMin = fromHM.Minutes()
			spec.WinToMin = toHM.Minutes()
		}

	case TypeDaily:
		if cfg.Interval == 0 {
			cfg.Interval = 1
		}
		if cfg.Interval < 1 || cfg.Interval > 3650 {
			return nil, nil, fmt.Errorf("%w: daily interval must be between 1 and 3650", ErrInvalidSchedule)
		}
		if err := populateClocks(&cfg, spec); err != nil {
			return nil, nil, err
		}

	case TypeWeekly, TypeWeekdays, TypeWeekends:
		if cfg.Interval == 0 {
			cfg.Interval = 1
		}
		if cfg.Interval < 1 || cfg.Interval > 520 {
			return nil, nil, fmt.Errorf("%w: weekly interval must be between 1 and 520", ErrInvalidSchedule)
		}
		switch cfg.Type {
		case TypeWeekdays:
			cfg.Interval = 1
			cfg.Weekdays = []int{1, 2, 3, 4, 5}
		case TypeWeekends:
			cfg.Interval = 1
			cfg.Weekdays = []int{6, 7}
		}
		if len(cfg.Weekdays) == 0 {
			return nil, nil, fmt.Errorf("%w: weekdays must not be empty", ErrInvalidSchedule)
		}
		uniqWD := make([]int, 0, len(cfg.Weekdays))
		for _, wd := range cfg.Weekdays {
			if wd < 1 || wd > 7 {
				return nil, nil, fmt.Errorf("%w: weekday %d must be ISO 1..7 (1=Mon, 7=Sun)", ErrInvalidSchedule, wd)
			}
			if !spec.WeekdaySet[wd] {
				spec.WeekdaySet[wd] = true
				uniqWD = append(uniqWD, wd)
			}
		}
		sort.Ints(uniqWD)
		cfg.Weekdays = uniqWD
		if err := populateClocks(&cfg, spec); err != nil {
			return nil, nil, err
		}

	case TypeMonthly:
		if cfg.Interval == 0 {
			cfg.Interval = 1
		}
		if cfg.Interval < 1 || cfg.Interval > 120 {
			return nil, nil, fmt.Errorf("%w: monthly interval must be between 1 and 120", ErrInvalidSchedule)
		}
		if len(cfg.Days) == 0 {
			return nil, nil, fmt.Errorf("%w: monthly days must not be empty", ErrInvalidSchedule)
		}
		seen := make(map[int]bool)
		uniqDays := make([]int, 0, len(cfg.Days))
		for _, d := range cfg.Days {
			if d < 1 || d > 31 {
				return nil, nil, fmt.Errorf("%w: monthly day %d must be 1..31", ErrInvalidSchedule, d)
			}
			if !seen[d] {
				seen[d] = true
				uniqDays = append(uniqDays, d)
			}
		}
		sort.Ints(uniqDays)
		cfg.Days = uniqDays
		cfg.OverflowPolicy = normalizeOverflow(cfg.OverflowPolicy)
		if cfg.OverflowPolicy == "" {
			return nil, nil, fmt.Errorf("%w: overflow_policy must be 'clamp' or 'skip'", ErrInvalidSchedule)
		}
		if err := populateClocks(&cfg, spec); err != nil {
			return nil, nil, err
		}

	case TypeYearly:
		if cfg.Interval == 0 {
			cfg.Interval = 1
		}
		if cfg.Interval < 1 || cfg.Interval > 50 {
			return nil, nil, fmt.Errorf("%w: yearly interval must be between 1 and 50", ErrInvalidSchedule)
		}
		if len(cfg.Dates) == 0 {
			return nil, nil, fmt.Errorf("%w: yearly dates must not be empty", ErrInvalidSchedule)
		}
		seen := make(map[[2]int]bool)
		uniqDates := make([]MonthDay, 0, len(cfg.Dates))
		for _, md := range cfg.Dates {
			if md.Month < 1 || md.Month > 12 {
				return nil, nil, fmt.Errorf("%w: yearly month %d must be 1..12", ErrInvalidSchedule, md.Month)
			}
			maxD := daysInMonth(2024, time.Month(md.Month)) // 2024 is leap year so Feb 29 is valid
			if md.Day < 1 || md.Day > maxD {
				return nil, nil, fmt.Errorf("%w: invalid day %d for month %d", ErrInvalidSchedule, md.Day, md.Month)
			}
			key := [2]int{md.Month, md.Day}
			if !seen[key] {
				seen[key] = true
				uniqDates = append(uniqDates, md)
			}
		}
		sort.Slice(uniqDates, func(i, j int) bool {
			if uniqDates[i].Month != uniqDates[j].Month {
				return uniqDates[i].Month < uniqDates[j].Month
			}
			return uniqDates[i].Day < uniqDates[j].Day
		})
		cfg.Dates = uniqDates
		cfg.OverflowPolicy = normalizeOverflow(cfg.OverflowPolicy)
		if cfg.OverflowPolicy == "" {
			return nil, nil, fmt.Errorf("%w: overflow_policy must be 'clamp' or 'skip'", ErrInvalidSchedule)
		}
		if err := populateClocks(&cfg, spec); err != nil {
			return nil, nil, err
		}

	default:
		return nil, nil, fmt.Errorf("%w: unsupported schedule type %q", ErrInvalidSchedule, cfg.Type)
	}

	spec.Config = cfg
	normalized, err := json.Marshal(cfg)
	if err != nil {
		return nil, nil, err
	}
	return spec, normalized, nil
}

func normalizeOverflow(p string) string {
	p = strings.TrimSpace(strings.ToLower(p))
	if p == "" || p == OverflowClamp {
		return OverflowClamp
	}
	if p == OverflowSkip {
		return OverflowSkip
	}
	return ""
}

func populateClocks(cfg *Config, spec *Spec) error {
	if len(cfg.Times) == 0 && cfg.Count > 0 {
		if cfg.Count > 48 {
			return fmt.Errorf("%w: count cannot exceed 48 per day", ErrInvalidSchedule)
		}
		fromStr := cfg.ActiveFrom
		toStr := cfg.ActiveTo
		if fromStr == "" {
			fromStr = "09:00"
		}
		if toStr == "" {
			toStr = "21:00"
		}
		fromHM, fromNorm, err := parseHM(fromStr)
		if err != nil {
			return err
		}
		toHM, toNorm, err := parseHM(toStr)
		if err != nil {
			return err
		}
		if toHM.Minutes() <= fromHM.Minutes() && cfg.Count > 1 {
			return fmt.Errorf("%w: active_to must be after active_from for uniform daily distribution", ErrInvalidSchedule)
		}
		cfg.ActiveFrom = fromNorm
		cfg.ActiveTo = toNorm

		generated := make([]string, 0, cfg.Count)
		if cfg.Count == 1 {
			generated = append(generated, fromNorm)
		} else {
			span := float64(toHM.Minutes() - fromHM.Minutes())
			for i := 0; i < cfg.Count; i++ {
				m := fromHM.Minutes() + int(math.Round(float64(i)*span/float64(cfg.Count-1)))
				generated = append(generated, fmt.Sprintf("%02d:%02d", m/60, m%60))
			}
		}
		cfg.Times = generated
	}

	if len(cfg.Times) == 0 {
		return fmt.Errorf("%w: times must not be empty", ErrInvalidSchedule)
	}
	if len(cfg.Times) > 48 {
		return fmt.Errorf("%w: too many times per day (max 48)", ErrInvalidSchedule)
	}

	seen := make(map[int]bool)
	clocks := make([]clockHM, 0, len(cfg.Times))
	for _, rawT := range cfg.Times {
		hm, _, err := parseHM(rawT)
		if err != nil {
			return err
		}
		if !seen[hm.Minutes()] {
			seen[hm.Minutes()] = true
			clocks = append(clocks, hm)
		}
	}
	sort.Slice(clocks, func(i, j int) bool {
		return clocks[i].Minutes() < clocks[j].Minutes()
	})
	normTimes := make([]string, len(clocks))
	for i, c := range clocks {
		normTimes[i] = fmt.Sprintf("%02d:%02d", c.Hour, c.Min)
	}
	cfg.Times = normTimes
	spec.Clocks = clocks
	return nil
}

func parseHM(s string) (clockHM, string, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return clockHM{}, "", fmt.Errorf("%w: invalid time %q (expected HH:MM)", ErrInvalidSchedule, s)
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return clockHM{}, "", fmt.Errorf("%w: invalid time %q (expected 00:00..23:59)", ErrInvalidSchedule, s)
	}
	return clockHM{Hour: h, Min: m}, fmt.Sprintf("%02d:%02d", h, m), nil
}

// NextOnOrAfter returns the earliest scheduled UTC Unix timestamp >= max(candidate, spec.StartAt), respecting EndAt.
func (s *Spec) NextOnOrAfter(candidate int64) (int64, bool) {
	if candidate < s.StartAt {
		candidate = s.StartAt
	}
	if s.EndAt != nil && candidate > *s.EndAt {
		return 0, false
	}

	var ts int64
	var ok bool

	switch s.Config.Type {
	case TypeOnce:
		if s.OnceUnix >= candidate && s.OnceUnix >= s.StartAt {
			ts, ok = s.OnceUnix, true
		}
	case TypeInterval:
		ts, ok = s.nextInterval(candidate)
	case TypeDaily:
		ts, ok = s.nextDaily(candidate)
	case TypeWeekly, TypeWeekdays, TypeWeekends:
		ts, ok = s.nextWeekly(candidate)
	case TypeMonthly:
		ts, ok = s.nextMonthly(candidate)
	case TypeYearly:
		ts, ok = s.nextYearly(candidate)
	}

	if !ok {
		return 0, false
	}
	if s.EndAt != nil && ts > *s.EndAt {
		return 0, false
	}
	return ts, true
}

// Preview computes up to limit upcoming timestamps >= from, respecting StartAt, EndAt, and optional maxRuns.
func (s *Spec) Preview(from int64, limit int, maxRuns *int) []int64 {
	if limit <= 0 {
		return nil
	}
	if maxRuns != nil && *maxRuns < limit {
		limit = *maxRuns
	}
	if limit <= 0 {
		return nil
	}

	out := make([]int64, 0, limit)
	cur := from
	for len(out) < limit {
		ts, ok := s.NextOnOrAfter(cur)
		if !ok {
			break
		}
		out = append(out, ts)
		if s.Config.Type == TypeOnce {
			break
		}
		cur = ts + 1
	}
	return out
}

func (s *Spec) nextInterval(candidate int64) (int64, bool) {
	// Anchor strictly to StartAt: StartAt + k * StepSec >= candidate
	var k int64
	if candidate > s.StartAt {
		diff := candidate - s.StartAt
		k = (diff + s.StepSec - 1) / s.StepSec
	}
	cur := s.StartAt + k*s.StepSec
	if !s.HasWindow {
		return cur, true
	}

	// Check up to 400 days of steps to avoid infinite loops if step never lands inside narrow window.
	maxSearch := cur + 400*86400
	for cur <= maxSearch {
		if s.EndAt != nil && cur > *s.EndAt {
			return 0, false
		}
		lt := time.Unix(cur, 0).In(s.Loc)
		mins := lt.Hour()*60 + lt.Minute()
		// Note: if StartAt had non-zero seconds, HH:MM window applies to minute-of-day.
		if inWindow(mins, s.WinFromMin, s.WinToMin) {
			return cur, true
		}
		cur += s.StepSec
	}
	return 0, false
}

func inWindow(mins, fromMin, toMin int) bool {
	if fromMin <= toMin {
		return mins >= fromMin && mins <= toMin
	}
	// Overnight window (e.g., 22:00 .. 06:00)
	return mins >= fromMin || mins <= toMin
}

func (s *Spec) nextDaily(candidate int64) (int64, bool) {
	startLocal := time.Unix(s.StartAt, 0).In(s.Loc)
	startJDN := julianDay(startLocal.Year(), int(startLocal.Month()), startLocal.Day())

	// Start searching 1 calendar day before candidate's local date to safely handle timezone/DST edges.
	candLocal := time.Unix(candidate, 0).In(s.Loc)
	candJDN := julianDay(candLocal.Year(), int(candLocal.Month()), candLocal.Day()) - 1
	if candJDN < startJDN {
		candJDN = startJDN
	}

	interval := s.Config.Interval
	rem := (candJDN - startJDN) % interval
	if rem != 0 {
		candJDN += interval - rem
	}

	for steps := 0; steps < 2000; steps++ {
		y, m, d := fromJulianDay(candJDN)
		slots := s.daySlots(y, time.Month(m), d)
		for _, ts := range slots {
			if ts >= candidate && ts >= s.StartAt {
				return ts, true
			}
		}
		if s.EndAt != nil && len(slots) > 0 && slots[0] > *s.EndAt {
			return 0, false
		}
		candJDN += interval
	}
	return 0, false
}

func (s *Spec) nextWeekly(candidate int64) (int64, bool) {
	startLocal := time.Unix(s.StartAt, 0).In(s.Loc)
	startMondayJDN := mondayJDN(startLocal.Year(), int(startLocal.Month()), startLocal.Day())

	candLocal := time.Unix(candidate, 0).In(s.Loc)
	curMondayJDN := mondayJDN(candLocal.Year(), int(candLocal.Month()), candLocal.Day())
	// Step back 1 week if needed? No, curMondayJDN already starts on Monday of candLocal's week;
	// check 1 week earlier only if candLocal is right at a Monday midnight DST edge:
	if curMondayJDN-7 >= startMondayJDN {
		curMondayJDN -= 7
	} else if curMondayJDN < startMondayJDN {
		curMondayJDN = startMondayJDN
	}

	intervalWeeks := s.Config.Interval
	weeksDiff := (curMondayJDN - startMondayJDN) / 7
	if rem := weeksDiff % intervalWeeks; rem != 0 {
		curMondayJDN += (intervalWeeks - rem) * 7
	}

	for w := 0; w < 1000; w++ {
		for isoWD := 1; isoWD <= 7; isoWD++ {
			if !s.WeekdaySet[isoWD] {
				continue
			}
			dayJDN := curMondayJDN + (isoWD - 1)
			y, m, d := fromJulianDay(dayJDN)
			for _, ts := range s.daySlots(y, time.Month(m), d) {
				if ts >= candidate && ts >= s.StartAt {
					return ts, true
				}
			}
		}
		yEnd, mEnd, dEnd := fromJulianDay(curMondayJDN)
		if s.EndAt != nil && resolveLocalDateTime(s.Loc, yEnd, time.Month(mEnd), dEnd, 0, 0).Unix() > *s.EndAt {
			return 0, false
		}
		curMondayJDN += intervalWeeks * 7
	}
	return 0, false
}

func (s *Spec) nextMonthly(candidate int64) (int64, bool) {
	startLocal := time.Unix(s.StartAt, 0).In(s.Loc)
	startYM := startLocal.Year()*12 + (int(startLocal.Month()) - 1)

	candLocal := time.Unix(candidate, 0).In(s.Loc)
	curYM := candLocal.Year()*12 + (int(candLocal.Month()) - 1) - 1
	if curYM < startYM {
		curYM = startYM
	}

	interval := s.Config.Interval
	if rem := (curYM - startYM) % interval; rem != 0 {
		curYM += interval - rem
	}

	for steps := 0; steps < 600; steps++ {
		year := curYM / 12
		month := time.Month((curYM % 12) + 1)
		dim := daysInMonth(year, month)

		seenDays := make(map[int]bool)
		var activeDays []int
		for _, reqDay := range s.Config.Days {
			actualDay := reqDay
			if reqDay > dim {
				if s.Config.OverflowPolicy == OverflowSkip {
					continue
				}
				actualDay = dim
			}
			if !seenDays[actualDay] {
				seenDays[actualDay] = true
				activeDays = append(activeDays, actualDay)
			}
		}
		sort.Ints(activeDays)

		for _, day := range activeDays {
			for _, ts := range s.daySlots(year, month, day) {
				if ts >= candidate && ts >= s.StartAt {
					return ts, true
				}
			}
		}

		if s.EndAt != nil && resolveLocalDateTime(s.Loc, year, month, 1, 0, 0).Unix() > *s.EndAt {
			return 0, false
		}
		curYM += interval
	}
	return 0, false
}

func (s *Spec) nextYearly(candidate int64) (int64, bool) {
	startLocal := time.Unix(s.StartAt, 0).In(s.Loc)
	startYear := startLocal.Year()

	candLocal := time.Unix(candidate, 0).In(s.Loc)
	curYear := candLocal.Year() - 1
	if curYear < startYear {
		curYear = startYear
	}

	interval := s.Config.Interval
	if rem := (curYear - startYear) % interval; rem != 0 {
		curYear += interval - rem
	}

	for steps := 0; steps < 200; steps++ {
		seenMD := make(map[[2]int]bool)
		var dates []MonthDay
		for _, md := range s.Config.Dates {
			dim := daysInMonth(curYear, time.Month(md.Month))
			actualDay := md.Day
			if md.Day > dim {
				if s.Config.OverflowPolicy == OverflowSkip {
					continue
				}
				actualDay = dim
			}
			key := [2]int{md.Month, actualDay}
			if !seenMD[key] {
				seenMD[key] = true
				dates = append(dates, MonthDay{Month: md.Month, Day: actualDay})
			}
		}
		sort.Slice(dates, func(i, j int) bool {
			if dates[i].Month != dates[j].Month {
				return dates[i].Month < dates[j].Month
			}
			return dates[i].Day < dates[j].Day
		})

		for _, md := range dates {
			for _, ts := range s.daySlots(curYear, time.Month(md.Month), md.Day) {
				if ts >= candidate && ts >= s.StartAt {
					return ts, true
				}
			}
		}

		if s.EndAt != nil && resolveLocalDateTime(s.Loc, curYear, time.January, 1, 0, 0).Unix() > *s.EndAt {
			return 0, false
		}
		curYear += interval
	}
	return 0, false
}

// daySlots resolves all configured Clocks on (year, month, day) in s.Loc, handling DST gaps/overlaps and deduplicating UTC instants.
func (s *Spec) daySlots(year int, month time.Month, day int) []int64 {
	out := make([]int64, 0, len(s.Clocks))
	seen := make(map[int64]bool, len(s.Clocks))
	for _, c := range s.Clocks {
		ts := resolveLocalDateTime(s.Loc, year, month, day, c.Hour, c.Min).Unix()
		if !seen[ts] {
			seen[ts] = true
			out = append(out, ts)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// resolveLocalDateTime converts local wall-clock (year, month, day, hour, min) to UTC instant:
// - Fall-back overlap (time occurs twice): picks the FIRST occurrence.
// - Spring-forward gap (non-existent local time): advances to the FIRST valid instant immediately after the gap.
func resolveLocalDateTime(loc *time.Location, year int, month time.Month, day, hour, min int) time.Time {
	t := time.Date(year, month, day, hour, min, 0, 0, loc)
	if t.Year() == year && t.Month() == month && t.Day() == day && t.Hour() == hour && t.Minute() == min {
		// Check if an earlier occurrence exists (in case Go returned second occurrence on overlap).
		earlier := t.Add(-1 * time.Hour).In(loc)
		if earlier.Year() == year && earlier.Month() == month && earlier.Day() == day && earlier.Hour() == hour && earlier.Minute() == min {
			return earlier.UTC()
		}
		return t.UTC()
	}

	// Non-existent local time due to forward DST jump!
	// Scan minute-by-minute starting 3 hours before t to find the exact first instant on (year, month, day)
	// where local wall clock >= requested (hour, min) (or next calendar day if jump crossed midnight).
	targetJDN := julianDay(year, int(month), day)
	targetMins := hour*60 + min
	probe := t.Add(-3 * time.Hour).Truncate(time.Minute)
	for i := 0; i < 420; i++ {
		lt := probe.In(loc)
		pJDN := julianDay(lt.Year(), int(lt.Month()), lt.Day())
		pMins := lt.Hour()*60 + lt.Minute()
		if pJDN > targetJDN || (pJDN == targetJDN && pMins >= targetMins) {
			return probe.UTC()
		}
		probe = probe.Add(time.Minute)
	}
	return t.UTC()
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func isoWeekday(year, month, day int) int {
	wd := time.Date(year, time.Month(month), day, 12, 0, 0, 0, time.UTC).Weekday()
	if wd == time.Sunday {
		return 7
	}
	return int(wd)
}

func mondayJDN(year, month, day int) int {
	return julianDay(year, month, day) - (isoWeekday(year, month, day) - 1)
}

// julianDay converts proleptic Gregorian date to Julian Day Number for exact DST-free day arithmetic.
func julianDay(year, month, day int) int {
	a := (14 - month) / 12
	y := year + 4800 - a
	m := month + 12*a - 3
	return day + (153*m+2)/5 + 365*y + y/4 - y/100 + y/400 - 32045
}

func fromJulianDay(jdn int) (year, month, day int) {
	a := jdn + 32044
	b := (4*a + 3) / 146097
	c := a - (146097*b)/4
	d := (4*c + 3) / 1461
	e := c - (1461*d)/4
	m := (5*e + 2) / 153
	day = e - (153*m+2)/5 + 1
	month = m + 3 - 12*(m/10)
	year = 100*b + d - 4800 + m/10
	return year, month, day
}
