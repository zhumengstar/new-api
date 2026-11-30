package common

import "testing"

func TestNormalizeRetryTimes(t *testing.T) {
	tests := []struct {
		name  string
		input int
		want  int
	}{
		{name: "negative", input: -1, want: 0},
		{name: "default", input: 0, want: 0},
		{name: "within limit", input: MaxRetryTimes, want: MaxRetryTimes},
		{name: "above limit", input: MaxRetryTimes + 1, want: MaxRetryTimes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeRetryTimes(tt.input); got != tt.want {
				t.Fatalf("NormalizeRetryTimes(%d) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}
