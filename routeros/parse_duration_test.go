package routeros

import (
	"math/big"
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	type args struct {
		s string
	}
	tests := []struct {
		name    string
		args    args
		want    time.Duration
		wantErr bool
	}{
		{name: "300ms", args: args{"300ms"}, want: time.Duration(300 * time.Millisecond), wantErr: false},
		{name: "300", args: args{"300"}, want: time.Duration(300 * time.Second), wantErr: false},
		{name: "300s", args: args{"300s"}, want: time.Duration(300 * time.Second), wantErr: false},
		{name: "00:00:10", args: args{"00:00:10"}, want: time.Duration(10 * time.Second), wantErr: false},
		{name: "2h45m", args: args{"2h45m"}, want: time.Duration(2*time.Hour + 45*time.Minute), wantErr: false},
		{name: "163w4d9h", args: args{"163w4d9h"}, want: time.Duration(98960400 * time.Second), wantErr: false},
		{name: "27489h", args: args{"27489h"}, want: time.Duration(98960400 * time.Second), wantErr: false},
		{name: "120ms", args: args{"0.12"}, want: time.Duration(120 * time.Millisecond), wantErr: false},
		{name: "1d 00:00:00", args: args{"1d 00:00:00"}, want: time.Duration(24 * time.Hour), wantErr: false},
		{name: "2w 1d 00:00:00", args: args{"2w 1d 00:00:00"}, want: time.Duration(24 * 15 * time.Hour), wantErr: false},
		{name: "1w2d3h4m5s", args: args{"1w2d3h4m5s"}, want: 9*24*time.Hour + 3*time.Hour + 4*time.Minute + 5*time.Second},
		{name: "500ms", args: args{"500ms"}, want: 500 * time.Millisecond},
		{name: "0s", args: args{"0s"}, want: 0},
		{name: "0", args: args{"0"}, want: 0},
		{name: "1us", args: args{"1us"}, want: time.Microsecond},
		{name: "1000us", args: args{"1000us"}, want: time.Millisecond},
		{name: "1ms500us", args: args{"1ms500us"}, want: 1500 * time.Microsecond},
		{name: "0 1d", args: args{"0 1d"}, want: 24 * time.Hour},
		{name: "0 00:00:10", args: args{"0 00:00:10"}, want: 10 * time.Second},
		{name: "0 0 1d", args: args{"0 0 1d"}, want: 24 * time.Hour},
		{name: "1d 0", args: args{"1d 0"}, want: 24 * time.Hour},
		{name: "0 0", args: args{"0 0"}, want: 0},
		{name: "empty", args: args{""}, wantErr: true},
		{name: "none", args: args{"none"}, wantErr: true},
		{name: "0 none", args: args{"0 none"}, wantErr: true},
		{name: "leading space", args: args{" 1d"}, wantErr: true},
		{name: "trailing space", args: args{"0 "}, wantErr: true},
		{name: "unknown unit", args: args{"1ns"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDuration(tt.args.s, time.Second)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseDuration() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("ParseDuration() got = %v, want %v", got, tt.want)
			}
		})
	}
}

// The base unit belongs to a number alone. The last number of a clock time is always in seconds.
func TestParseDurationBaseUnit(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"10":            10 * time.Millisecond,
		"0.1":           100 * time.Microsecond,
		"1s10":          1010 * time.Millisecond,
		"10s":           10 * time.Second,
		"00:00:10":      10 * time.Second,
		"00:00:10.5":    10500 * time.Millisecond,
		"01:02:03":      time.Hour + 2*time.Minute + 3*time.Second,
		"00:00:10ms":    10 * time.Millisecond,
		"1d00:00:10":    24*time.Hour + 10*time.Second,
		"1d 00:00:10":   24*time.Hour + 10*time.Second,
		"5 00:00:10":    10*time.Second + 5*time.Millisecond,
		"00:00:10 5":    10*time.Second + 5*time.Millisecond,
		"1w 1d 0:00:10": 8*24*time.Hour + 10*time.Second,
	} {
		t.Run(in, func(t *testing.T) {
			if got, err := ParseDuration(in, time.Millisecond); err != nil || got != want {
				t.Errorf("ParseDuration() = %v, %v, want %v", got, err, want)
			}
		})
	}
}

// ParseDuration and the parser of the parse_duration function are separate: ParseDuration has to accept what existing
// configurations contain, the function is strict. This table records where they differ. One difference is not in it:
// ParseDuration can be a nanosecond short for a fraction with many digits, such as "0.00100000000000000000s".
func TestParseDurationAgainstFunction(t *testing.T) {
	const day, week = 24 * time.Hour, 7 * 24 * time.Hour

	check := func(in string, want time.Duration, wantErr, wantFunctionErr bool) {
		t.Run(in, func(t *testing.T) {
			got, err := ParseDuration(in, time.Second)
			if (err != nil) != wantErr || got != want {
				t.Errorf("ParseDuration() = %v, %v, want %v, error = %t", got, err, want, wantErr)
			}

			seconds, err := parseDuration(in)
			if (err != nil) != wantFunctionErr {
				t.Fatalf("parseDuration() = %v, %v, want error = %t", seconds, err, wantFunctionErr)
			}
			if err != nil {
				return
			}
			wantSeconds := new(big.Float).SetPrec(numberPrecision).SetRat(big.NewRat(int64(want), int64(time.Second)))
			if seconds.Cmp(wantSeconds) != 0 {
				t.Errorf("parseDuration() = %s, want %v", seconds.Text('g', 30), want)
			}
		})
	}

	for in, want := range map[string]time.Duration{
		"1w2d3h4m5s":     week + 2*day + 3*time.Hour + 4*time.Minute + 5*time.Second,
		"00:00:10":       10 * time.Second,
		"00:00:10.5":     10500 * time.Millisecond,
		"36:00:00":       36 * time.Hour,
		"1d 00:00:00":    day,
		"1d00:00:01":     day + time.Second,
		"2w 1d 03:04:05": 2*week + day + 3*time.Hour + 4*time.Minute + 5*time.Second,
		"1w2d 3h":        week + 2*day + 3*time.Hour,
		"500ms":          500 * time.Millisecond,
		"1s150ms":        1150 * time.Millisecond,
		"1us":            time.Microsecond,
		"1000us":         time.Millisecond,
		"1ms500us":       1500 * time.Microsecond,
		"0.5ms":          500 * time.Microsecond,
		"0s":             0,
		"0":              0,
		"300":            5 * time.Minute,
		"0.12":           120 * time.Millisecond,
		"1.5h":           90 * time.Minute,
		"4294967295":     maxDurationSeconds * time.Second,
	} {
		check(in, want, false, false)
	}

	// Only the function rejects these.
	for in, want := range map[string]time.Duration{
		// A number without a unit next to another part, in seconds.
		"0 1d": day,
		"5 1d": day + 5*time.Second,
		"1d 0": day,
		"1h30": time.Hour + 30*time.Second,
		// Units that repeat or are out of order.
		"1h1h":        2 * time.Hour,
		"1s2m":        2*time.Minute + time.Second,
		"1h 00:00:01": time.Hour + time.Second,
		// More than 59 minutes or seconds in a clock time.
		"00:60:00": time.Hour,
		"00:00:60": time.Minute,
		// Minutes or seconds in a clock time that do not have two digits.
		"1:2:3":    time.Hour + 2*time.Minute + 3*time.Second,
		"00:10:":   10 * time.Minute,
		"00:001:0": time.Minute,
		// A unit in a clock time, or a part after it.
		"00:00:10s":   10 * time.Second,
		"00:00:10ms":  10 * time.Millisecond,
		"00:00:10 1d": day + 10*time.Second,
		// A fraction before the seconds of a clock time.
		"1.5:00:00":     90 * time.Minute,
		"00:1.5:00":     90 * time.Second,
		"1.5d 00:00:01": 36*time.Hour + time.Second,
		// A decimal point without digits on both sides.
		".5s": 500 * time.Millisecond,
		"1.s": time.Second,
		// Less than a microsecond.
		"0.5us":     500 * time.Nanosecond,
		"0.0000001": 100 * time.Nanosecond,
		// More than the limit of RouterOS.
		"4294967296": (maxDurationSeconds + 1) * time.Second,
	} {
		check(in, want, false, true)
	}

	for _, in := range []string{"", " ", " 5s", "5s ", "-5s", "none", "infinity", "immediately", "5S", "1ns", "1y", "1e3", "01:30"} {
		check(in, 0, true, true)
	}
}
