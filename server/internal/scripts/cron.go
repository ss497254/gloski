package scripts

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const minInterval = 10 * time.Second

// ValidateSchedule checks whether schedule is empty, a valid duration (>= 10s),
// or a valid 5-field cron expression.
func ValidateSchedule(schedule string) error {
	s := strings.TrimSpace(schedule)
	if s == "" {
		return nil
	}
	_, err := parseSchedule(s)
	return err
}

// Due reports whether schedule should trigger at now given lastScheduled.
func Due(schedule string, lastScheduled *time.Time, now time.Time) (bool, error) {
	s := strings.TrimSpace(schedule)
	if s == "" {
		return false, nil
	}
	parsed, err := parseSchedule(s)
	if err != nil {
		return false, err
	}
	return parsed.due(lastScheduled, now.UTC()), nil
}

type parsedSchedule struct {
	interval time.Duration
	cron     *cronExpr
}

func (p parsedSchedule) due(last *time.Time, now time.Time) bool {
	if p.interval > 0 {
		if last == nil || last.IsZero() {
			return true
		}
		return now.Sub(last.UTC()) >= p.interval
	}
	if p.cron == nil {
		return false
	}
	slot := now.UTC().Truncate(time.Minute)
	if last != nil && !last.IsZero() && !slot.After(last.UTC().Truncate(time.Minute)) {
		return false
	}
	return p.cron.matches(slot)
}

func parseSchedule(raw string) (parsedSchedule, error) {
	switch strings.ToLower(raw) {
	case "@hourly":
		raw = "0 * * * *"
	case "@daily", "@midnight":
		raw = "0 0 * * *"
	case "@weekly":
		raw = "0 0 * * 0"
	}
	if strings.HasPrefix(strings.ToLower(raw), "@every ") {
		raw = strings.TrimSpace(raw[len("@every "):])
	}
	if d, err := time.ParseDuration(raw); err == nil {
		if d < minInterval {
			return parsedSchedule{}, fmt.Errorf("schedule interval must be at least %s", minInterval)
		}
		return parsedSchedule{interval: d}, nil
	}
	expr, err := parseCron(raw)
	if err != nil {
		return parsedSchedule{}, err
	}
	return parsedSchedule{cron: expr}, nil
}

type cronExpr struct {
	minute [60]bool
	hour   [24]bool
	dom    [32]bool
	month  [13]bool
	dow    [7]bool
	domAll bool
	dowAll bool
}

func (c *cronExpr) matches(t time.Time) bool {
	if !c.minute[t.Minute()] || !c.hour[t.Hour()] || !c.month[int(t.Month())] {
		return false
	}
	domMatch := c.dom[t.Day()]
	dowMatch := c.dow[int(t.Weekday())]
	if !c.domAll && !c.dowAll {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

func parseCron(raw string) (*cronExpr, error) {
	fields := strings.Fields(raw)
	if len(fields) != 5 {
		return nil, fmt.Errorf("schedule must be a duration (e.g. 5m) or 5-field cron expression")
	}
	expr := &cronExpr{
		domAll: fields[2] == "*",
		dowAll: fields[4] == "*",
	}
	if err := fillCronField(fields[0], 0, 59, expr.minute[:], false); err != nil {
		return nil, fmt.Errorf("minute field: %w", err)
	}
	if err := fillCronField(fields[1], 0, 23, expr.hour[:], false); err != nil {
		return nil, fmt.Errorf("hour field: %w", err)
	}
	if err := fillCronField(fields[2], 1, 31, expr.dom[:], false); err != nil {
		return nil, fmt.Errorf("day-of-month field: %w", err)
	}
	if err := fillCronField(fields[3], 1, 12, expr.month[:], false); err != nil {
		return nil, fmt.Errorf("month field: %w", err)
	}
	if err := fillCronField(fields[4], 0, 7, expr.dow[:], true); err != nil {
		return nil, fmt.Errorf("day-of-week field: %w", err)
	}
	return expr, nil
}

func fillCronField(spec string, min, max int, target []bool, wrapSunday bool) error {
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("empty cron item")
		}
		step := 1
		rangePart := part
		if idx := strings.IndexByte(part, '/'); idx >= 0 {
			rangePart = part[:idx]
			parsedStep, err := strconv.Atoi(part[idx+1:])
			if err != nil || parsedStep <= 0 {
				return fmt.Errorf("invalid step %q", part)
			}
			step = parsedStep
		}

		var start, end int
		switch {
		case rangePart == "*":
			start, end = min, max
			if wrapSunday {
				end = 6
			}
		case strings.Contains(rangePart, "-"):
			bounds := strings.SplitN(rangePart, "-", 2)
			var err error
			start, err = strconv.Atoi(bounds[0])
			if err != nil {
				return fmt.Errorf("invalid range %q", part)
			}
			end, err = strconv.Atoi(bounds[1])
			if err != nil {
				return fmt.Errorf("invalid range %q", part)
			}
			if start < min || end > max || start > end {
				return fmt.Errorf("range %q out of [%d..%d]", part, min, max)
			}
		default:
			val, err := strconv.Atoi(rangePart)
			if err != nil || val < min || val > max {
				return fmt.Errorf("value %q out of [%d..%d]", part, min, max)
			}
			start, end = val, val
		}

		for v := start; v <= end; v += step {
			idx := v
			if wrapSunday && idx == 7 {
				idx = 0
			}
			target[idx] = true
		}
	}
	return nil
}
