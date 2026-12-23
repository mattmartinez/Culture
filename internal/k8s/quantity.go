package k8s

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ParseCPUMilli converts a Kubernetes CPU quantity string into millicores.
// Nonzero sub-millicore values round up to 1m, matching kubectl top output.
func ParseCPUMilli(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty cpu quantity")
	}

	switch {
	case strings.HasSuffix(s, "n"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "n"), 64)
		if err != nil {
			return 0, fmt.Errorf("invalid nanocore cpu %q: %w", raw, err)
		}
		if v <= 0 {
			return 0, nil
		}
		if v < 1_000_000 {
			return 1, nil
		}
		return int64(math.Round(v / 1_000_000)), nil
	case strings.HasSuffix(s, "u"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "u"), 64)
		if err != nil {
			return 0, fmt.Errorf("invalid microcore cpu %q: %w", raw, err)
		}
		if v <= 0 {
			return 0, nil
		}
		if v < 1_000 {
			return 1, nil
		}
		return int64(math.Round(v / 1_000)), nil
	case strings.HasSuffix(s, "m"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "m"), 64)
		if err != nil {
			return 0, fmt.Errorf("invalid millicore cpu %q: %w", raw, err)
		}
		if v < 0 {
			return 0, nil
		}
		return int64(math.Round(v)), nil
	default:
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid core cpu %q: %w", raw, err)
		}
		if v <= 0 {
			return 0, nil
		}
		m := v * 1000
		if m < 1 {
			return 1, nil
		}
		return int64(math.Round(m)), nil
	}
}

var memMultipliers = []struct {
	suffix string
	scale  float64
}{
	{"Ki", 1024},
	{"Mi", 1024 * 1024},
	{"Gi", 1024 * 1024 * 1024},
	{"Ti", 1024 * 1024 * 1024 * 1024},
	{"Pi", 1024 * 1024 * 1024 * 1024 * 1024},
	{"Ei", 1024 * 1024 * 1024 * 1024 * 1024 * 1024},
	{"k", 1e3},
	{"M", 1e6},
	{"G", 1e9},
	{"T", 1e12},
	{"P", 1e15},
	{"E", 1e18},
	{"m", 1e-3},
}

// ParseMemBytes converts a Kubernetes memory quantity string into bytes.
func ParseMemBytes(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty memory quantity")
	}

	for _, entry := range memMultipliers {
		if strings.HasSuffix(s, entry.suffix) {
			num := strings.TrimSuffix(s, entry.suffix)
			v, err := strconv.ParseFloat(num, 64)
			if err != nil {
				return 0, fmt.Errorf("invalid memory quantity %q: %w", raw, err)
			}
			if v < 0 {
				return 0, nil
			}
			return int64(math.Round(v * entry.scale)), nil
		}
	}

	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid memory bytes %q: %w", raw, err)
	}
	if v < 0 {
		return 0, nil
	}
	return int64(math.Round(v)), nil
}
