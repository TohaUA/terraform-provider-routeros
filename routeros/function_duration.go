package routeros

import (
	"context"
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/function"
)

// The two functions share one domain, so that every result of one is a valid argument of the other: whole microseconds,
// the smallest RouterOS unit, up to the limit of time values in the RouterOS documentation (see PropKeepaliveRw).
const maxDurationSeconds = 1<<32 - 1

// The errors leave the value out, because Terraform prints them even when the argument is sensitive.
var (
	errDurationNegative   = errors.New("the duration must not be negative")
	errDurationRange      = errors.New("the duration must not be longer than 4294967295 seconds")
	errDurationResolution = errors.New("the duration must be a whole number of microseconds, the smallest RouterOS unit")
)

// numberPrecision is the precision Terraform gives to the numbers of a configuration. With it, the result for "100ms"
// equals the literal 0.1.
const numberPrecision = 512

var durationUnits = []struct {
	name         string
	microseconds int64
}{
	{"w", 7 * 24 * 3600 * 1e6}, {"d", 24 * 3600 * 1e6}, {"h", 3600 * 1e6}, {"m", 60 * 1e6}, {"s", 1e6}, {"ms", 1e3}, {"us", 1},
}

// The capture groups of each notation follow durationUnits.
var durationNotations = []*regexp.Regexp{
	// 1w2d3h4m5s6ms7us
	regexp.MustCompile(`^(?:(\d+(?:\.\d+)?)w ?)?(?:(\d+(?:\.\d+)?)d ?)?(?:(\d+(?:\.\d+)?)h ?)?(?:(\d+(?:\.\d+)?)m ?)?` +
		`(?:(\d+(?:\.\d+)?)s ?)?(?:(\d+(?:\.\d+)?)ms ?)?(?:(\d+(?:\.\d+)?)us)?$`),
	// 1w 2d 03:04:05.006
	regexp.MustCompile(`^(?:(\d+)w ?)?(?:(\d+)d ?)?(\d+):([0-5]\d):([0-5]\d(?:\.\d+)?)$`),
	// 300, in seconds
	regexp.MustCompile(`^()()()()(\d+(?:\.\d+)?)$`),
}

// parseDuration is stricter than ParseDuration, which serves the diff suppression of existing resources: that one also
// accepts values such as "1h30", "1s2m" and "0.5us", and it rounds. TestParseDurationAgainstFunction lists the differences.
func parseDuration(s string) (*big.Float, error) {
	switch {
	case strings.TrimSpace(s) == "":
		return nil, errors.New("the duration must not be blank")
	case strings.TrimSpace(s) != s:
		return nil, errors.New("the duration must not start or end with whitespace")
	case strings.HasPrefix(s, "-"):
		return nil, errDurationNegative
	}

	for _, notation := range durationNotations {
		match := notation.FindStringSubmatch(s)
		if match == nil {
			continue
		}

		total := new(big.Rat)
		for i, digits := range match[1:] {
			if value, ok := new(big.Rat).SetString(digits); ok {
				total.Add(total, value.Mul(value, big.NewRat(durationUnits[i].microseconds, 1)))
			}
		}

		if total.Cmp(big.NewRat(maxDurationSeconds*1e6, 1)) > 0 {
			return nil, errDurationRange
		}
		if !total.IsInt() {
			return nil, errDurationResolution
		}

		return new(big.Float).SetPrec(numberPrecision).SetRat(total.Quo(total, big.NewRat(1e6, 1))), nil
	}

	return nil, errors.New("the value is not a RouterOS duration such as 1d2h3m4s, 500ms, 1d 02:03:04 or 300 (seconds)")
}

func formatDuration(seconds *big.Float) (string, error) {
	if seconds.Cmp(big.NewFloat(maxDurationSeconds)) > 0 {
		return "", errDurationRange
	}

	// A number calculated as a float64, as by pow() in Terraform, stands for the shortest decimal with that value.
	if f, accuracy := seconds.Float64(); accuracy == big.Exact {
		shortest := strconv.FormatFloat(f, 'g', -1, 64)
		seconds, _, _ = big.ParseFloat(shortest, 10, numberPrecision, big.ToNearestEven)
	}

	// A decimal fraction has no exact binary form, so a whole number of microseconds is only met approximately. That
	// includes zero: 0.3 - 0.1 - 0.2 leaves a remainder.
	const minTolerance, maxTolerance = 1e-6, 0.01
	exact := new(big.Float).SetPrec(numberPrecision).Mul(seconds, big.NewFloat(1e6))
	if exact.Cmp(big.NewFloat(-minTolerance)) < 0 {
		return "", errDurationNegative
	}
	total, _ := new(big.Float).Add(exact, big.NewFloat(0.5)).Int64()
	// The rounding error of a float64 grows with the number, and later arithmetic keeps it: allow for a few of its steps.
	// The upper limit still tells a fraction of a microsecond from an error.
	tolerance := min(max(float64(total)*0x1p-50, minTolerance), maxTolerance)
	diff, _ := new(big.Float).Sub(exact, new(big.Float).SetInt64(total)).Float64()
	if diff > tolerance || diff < -tolerance {
		return "", errDurationResolution
	}

	if total == 0 {
		return "0s", nil
	}

	var res strings.Builder
	for _, unit := range durationUnits {
		if n := total / unit.microseconds; n > 0 {
			res.WriteString(strconv.FormatInt(n, 10) + unit.name)
		}
		total %= unit.microseconds
	}

	return res.String(), nil
}

type parseDurationFunction struct{}

func newParseDurationFunction() function.Function { return parseDurationFunction{} }

func (parseDurationFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = "parse_duration"
}

func (parseDurationFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Summary: "Convert a RouterOS duration to seconds",
		MarkdownDescription: "Converts a RouterOS duration to a number of seconds. The result has a fraction if the " +
			"duration has a part below one second: `1s150ms` is `1.15`.\n\n" +
			"The function accepts these notations:\n\n" +
			"- Units, from the largest to the smallest and each at most once: `w`, `d`, `h`, `m`, `s`, `ms`, `us`. " +
			"A number can have a fraction and can exceed the next unit, as in `1.5h` or `90m`.\n" +
			"- A clock time, with optional weeks and days: `02:03:04`, `1d 02:03:04`, `1w2d03:04:05.5`. It needs hours, " +
			"minutes and seconds, because `01:30` is ambiguous.\n" +
			"- A number without a unit, which is in seconds: `300`. Some RouterOS properties use another unit for such " +
			"a number.\n\n" +
			"Anything else is an error: a blank value, surrounding whitespace, a negative duration, a word such as " +
			"`infinity`, more than 4294967295 seconds, or a fraction of a microsecond.",
		Parameters: []function.Parameter{
			function.StringParameter{
				Name:                "duration",
				MarkdownDescription: "RouterOS duration, for example `1d2h3m4s`.",
			},
		},
		Return: function.NumberReturn{},
	}
}

func (parseDurationFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var duration string
	if resp.Error = req.Arguments.Get(ctx, &duration); resp.Error != nil {
		return
	}

	seconds, err := parseDuration(duration)
	if err != nil {
		resp.Error = function.NewArgumentFuncError(0, err.Error())
		return
	}

	resp.Error = resp.Result.Set(ctx, seconds)
}

type formatDurationFunction struct{}

func newFormatDurationFunction() function.Function { return formatDurationFunction{} }

func (formatDurationFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = "format_duration"
}

func (formatDurationFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Summary: "Convert seconds to a RouterOS duration",
		MarkdownDescription: "Converts a number of seconds to a RouterOS duration in its canonical form: the units `w`, " +
			"`d`, `h`, `m`, `s`, `ms` and `us` from the largest to the smallest, without the ones that are zero. " +
			"`93784` becomes `1d2h3m4s`, `1.15` becomes `1s150ms`, and `0` becomes `0s`.\n\n" +
			"A negative number, more than 4294967295 seconds, or a fraction of a microsecond is an error. " +
			"`parse_duration` turns every result back into the same number.",
		Parameters: []function.Parameter{
			function.NumberParameter{
				Name:                "seconds",
				MarkdownDescription: "Number of seconds. It can have a fraction.",
			},
		},
		Return: function.StringReturn{},
	}
}

func (formatDurationFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var seconds *big.Float
	if resp.Error = req.Arguments.Get(ctx, &seconds); resp.Error != nil {
		return
	}

	duration, err := formatDuration(seconds)
	if err != nil {
		resp.Error = function.NewArgumentFuncError(0, err.Error())
		return
	}

	resp.Error = resp.Result.Set(ctx, duration)
}
