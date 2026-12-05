package schedule_test

import (
	"encoding/json"
	"testing"
	"time"

	"pingme/internal/schedule"
)

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return tm
}

func TestAllScheduleTypesAndEdgeCases(t *testing.T) {
	t.Run("once", func(t *testing.T) {
		start := mustTime(t, "2026-12-05T12:00:00+03:00").Unix()
		raw := json.RawMessage(`{"type":"once","datetime":"2026-12-15T18:00:00+03:00"}`)
		spec, _, err := schedule.ParseAndValidate(raw, "Europe/Moscow", start, nil)
		if err != nil {
			t.Fatalf("parse once: %v", err)
		}
		got := spec.Preview(start, 5, nil)
		want := mustTime(t, "2026-12-15T18:00:00+03:00").Unix()
		if len(got) != 1 || got[0] != want {
			t.Fatalf("got %v, want [%d]", got, want)
		}
	})

	t.Run("interval anchored to start_at with active window", func(t *testing.T) {
		start := mustTime(t, "2026-12-05T09:00:00+03:00").Unix()
		raw := json.RawMessage(`{"type":"interval","every":5,"unit":"hours","active_from":"09:00","active_to":"22:00"}`)
		spec, _, err := schedule.ParseAndValidate(raw, "Europe/Moscow", start, nil)
		if err != nil {
			t.Fatalf("parse interval: %v", err)
		}
		// 09:00, 14:00, 19:00, (00:00 skipped), (05:00 skipped), next day 10:00, 15:00
		got := spec.Preview(start, 5, nil)
		expected := []string{
			"2026-12-05T09:00:00+03:00",
			"2026-12-05T14:00:00+03:00",
			"2026-12-05T19:00:00+03:00",
			"2026-12-06T10:00:00+03:00",
			"2026-12-06T15:00:00+03:00",
		}
		assertTimes(t, got, expected)
	})

	t.Run("daily uniform count distribution and N-day interval", func(t *testing.T) {
		start := mustTime(t, "2026-12-05T08:00:00+03:00").Unix()
		raw := json.RawMessage(`{"type":"daily","interval":3,"count":3,"active_from":"09:00","active_to":"21:00"}`)
		spec, _, err := schedule.ParseAndValidate(raw, "Europe/Moscow", start, nil)
		if err != nil {
			t.Fatalf("parse daily: %v", err)
		}
		got := spec.Preview(start, 5, nil)
		expected := []string{
			"2026-12-05T09:00:00+03:00",
			"2026-12-05T15:00:00+03:00",
			"2026-12-05T21:00:00+03:00",
			"2026-12-08T09:00:00+03:00",
			"2026-12-08T15:00:00+03:00",
		}
		assertTimes(t, got, expected)
	})

	t.Run("weekly every 2 weeks Mon Wed Fri", func(t *testing.T) {
		// 2026-12-07 is Monday
		start := mustTime(t, "2026-12-07T10:00:00+03:00").Unix()
		raw := json.RawMessage(`{"type":"weekly","interval":2,"weekdays":[1,3,5],"times":["19:00"]}`)
		spec, _, err := schedule.ParseAndValidate(raw, "Europe/Moscow", start, nil)
		if err != nil {
			t.Fatalf("parse weekly: %v", err)
		}
		got := spec.Preview(start, 5, nil)
		expected := []string{
			"2026-12-07T19:00:00+03:00", // Mon W1
			"2026-12-09T19:00:00+03:00", // Wed W1
			"2026-12-11T19:00:00+03:00", // Fri W1
			"2026-12-21T19:00:00+03:00", // Mon W3 (W2 skipped)
			"2026-12-23T19:00:00+03:00", // Wed W3
		}
		assertTimes(t, got, expected)
	})

	t.Run("weekdays and weekends", func(t *testing.T) {
		// 2026-12-04 is Friday
		start := mustTime(t, "2026-12-04T08:00:00+03:00").Unix()
		wdSpec, _, err := schedule.ParseAndValidate(json.RawMessage(`{"type":"weekdays","times":["09:00"]}`), "Europe/Moscow", start, nil)
		if err != nil {
			t.Fatalf("parse weekdays: %v", err)
		}
		assertTimes(t, wdSpec.Preview(start, 3, nil), []string{
			"2026-12-04T09:00:00+03:00", // Fri
			"2026-12-07T09:00:00+03:00", // Mon
			"2026-12-08T09:00:00+03:00", // Tue
		})

		weSpec, _, err := schedule.ParseAndValidate(json.RawMessage(`{"type":"weekends","times":["11:00"]}`), "Europe/Moscow", start, nil)
		if err != nil {
			t.Fatalf("parse weekends: %v", err)
		}
		assertTimes(t, weSpec.Preview(start, 3, nil), []string{
			"2026-12-05T11:00:00+03:00", // Sat
			"2026-12-06T11:00:00+03:00", // Sun
			"2026-12-12T11:00:00+03:00", // Sat
		})
	})

	t.Run("monthly 31st clamp with deduplication vs skip", func(t *testing.T) {
		start := mustTime(t, "2026-01-15T00:00:00Z").Unix()
		// Clamp with [28, 31] in Feb 2026 (non-leap): both map to Feb 28 -> deduplicated to 1 slot!
		clampSpec, _, err := schedule.ParseAndValidate(
			json.RawMessage(`{"type":"monthly","interval":1,"days":[28,31],"times":["12:00"],"overflow_policy":"clamp"}`),
			"UTC", start, nil,
		)
		if err != nil {
			t.Fatalf("parse monthly clamp: %v", err)
		}
		assertTimes(t, clampSpec.Preview(start, 5, nil), []string{
			"2026-01-28T12:00:00Z",
			"2026-01-31T12:00:00Z",
			"2026-02-28T12:00:00Z", // deduplicated!
			"2026-03-28T12:00:00Z",
			"2026-03-31T12:00:00Z",
		})

		// Skip 31st in short months
		skipSpec, _, err := schedule.ParseAndValidate(
			json.RawMessage(`{"type":"monthly","interval":1,"days":[31],"times":["12:00"],"overflow_policy":"skip"}`),
			"UTC", start, nil,
		)
		if err != nil {
			t.Fatalf("parse monthly skip: %v", err)
		}
		assertTimes(t, skipSpec.Preview(start, 4, nil), []string{
			"2026-01-31T12:00:00Z",
			"2026-03-31T12:00:00Z",
			"2026-05-31T12:00:00Z",
			"2026-07-31T12:00:00Z",
		})
	})

	t.Run("yearly Feb 29 leap year clamp vs skip", func(t *testing.T) {
		start := mustTime(t, "2026-01-01T00:00:00Z").Unix()
		clampSpec, _, err := schedule.ParseAndValidate(
			json.RawMessage(`{"type":"yearly","interval":1,"dates":[{"month":2,"day":29}],"times":["09:00"],"overflow_policy":"clamp"}`),
			"UTC", start, nil,
		)
		if err != nil {
			t.Fatalf("parse yearly clamp: %v", err)
		}
		assertTimes(t, clampSpec.Preview(start, 4, nil), []string{
			"2026-02-28T09:00:00Z",
			"2027-02-28T09:00:00Z",
			"2028-02-29T09:00:00Z", // leap year!
			"2029-02-28T09:00:00Z",
		})

		skipSpec, _, err := schedule.ParseAndValidate(
			json.RawMessage(`{"type":"yearly","interval":1,"dates":[{"month":2,"day":29}],"times":["09:00"],"overflow_policy":"skip"}`),
			"UTC", start, nil,
		)
		if err != nil {
			t.Fatalf("parse yearly skip: %v", err)
		}
		assertTimes(t, skipSpec.Preview(start, 2, nil), []string{
			"2028-02-29T09:00:00Z",
			"2032-02-29T09:00:00Z",
		})
	})

	t.Run("DST spring-forward gap and fall-back overlap in America/New_York", func(t *testing.T) {
		// Spring forward in NY: 2026-03-08 02:00 EST -> 03:00 EDT.
		// 02:30 does not exist -> must shift forward to 03:00 EDT (-04:00), NOT 01:30 EST!
		startSpring := mustTime(t, "2026-03-07T00:00:00-05:00").Unix()
		springSpec, _, err := schedule.ParseAndValidate(
			json.RawMessage(`{"type":"daily","interval":1,"times":["02:30"]}`),
			"America/New_York", startSpring, nil,
		)
		if err != nil {
			t.Fatalf("parse spring dst: %v", err)
		}
		assertTimes(t, springSpec.Preview(startSpring, 3, nil), []string{
			"2026-03-07T02:30:00-05:00",
			"2026-03-08T03:00:00-04:00", // gap shifted forward to 03:00 EDT!
			"2026-03-09T02:30:00-04:00",
		})

		// Fall back in NY: 2026-11-01 01:30 occurs twice (EDT -04:00 then EST -05:00).
		// Must pick FIRST occurrence (-04:00) and fire once per day.
		startFall := mustTime(t, "2026-10-31T00:00:00-04:00").Unix()
		fallSpec, _, err := schedule.ParseAndValidate(
			json.RawMessage(`{"type":"daily","interval":1,"times":["01:30"]}`),
			"America/New_York", startFall, nil,
		)
		if err != nil {
			t.Fatalf("parse fall dst: %v", err)
		}
		assertTimes(t, fallSpec.Preview(startFall, 3, nil), []string{
			"2026-10-31T01:30:00-04:00",
			"2026-11-01T01:30:00-04:00", // first occurrence!
			"2026-11-02T01:30:00-05:00",
		})
	})

	t.Run("end_at and max_runs limits", func(t *testing.T) {
		start := mustTime(t, "2026-12-05T09:00:00Z").Unix()
		end := mustTime(t, "2026-12-06T23:59:59Z").Unix()
		spec, _, err := schedule.ParseAndValidate(
			json.RawMessage(`{"type":"daily","interval":1,"times":["10:00"]}`),
			"UTC", start, &end,
		)
		if err != nil {
			t.Fatalf("parse limits: %v", err)
		}
		assertTimes(t, spec.Preview(start, 5, nil), []string{
			"2026-12-05T10:00:00Z",
			"2026-12-06T10:00:00Z",
		})
		maxRuns := 1
		assertTimes(t, spec.Preview(start, 5, &maxRuns), []string{
			"2026-12-05T10:00:00Z",
		})
	})
}

func assertTimes(t *testing.T, got []int64, wantRFC3339 []string) {
	t.Helper()
	if len(got) != len(wantRFC3339) {
		var gotStr []string
		for _, ts := range got {
			gotStr = append(gotStr, time.Unix(ts, 0).UTC().Format(time.RFC3339))
		}
		t.Fatalf("len mismatch: got %v, want %v", gotStr, wantRFC3339)
	}
	for i, w := range wantRFC3339 {
		wt := mustTime(t, w).Unix()
		if got[i] != wt {
			t.Fatalf("idx %d: got %s (%d), want %s (%d)",
				i, time.Unix(got[i], 0).UTC().Format(time.RFC3339), got[i], w, wt)
		}
	}
}
