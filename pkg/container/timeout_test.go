package container

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUpdateTimeoutLabels(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		absent   bool
		expected int
	}{
		{name: "absent", absent: true, expected: 1},
		{name: "empty", value: "", expected: 1},
		{name: "invalid", value: "invalid", expected: 1},
		{name: "numeric", value: "3", expected: 3},
		{name: "zero", value: "0", expected: 0},
		{name: "negative", value: "-2", expected: -2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			labels := map[string]string{}
			if !tc.absent {
				labels[preUpdateTimeoutLabel] = tc.value
				labels[postUpdateTimeoutLabel] = tc.value
			}
			c := MockContainer(WithLabels(labels))
			require.Equal(t, tc.expected, c.PreUpdateTimeout())
			require.Equal(t, tc.expected, c.PostUpdateTimeout())
		})
	}
}
