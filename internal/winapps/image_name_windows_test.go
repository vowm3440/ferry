//go:build windows

package winapps

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestProcessImageNameUsesSmallStackBufferAndGrowsOnDemand(t *testing.T) {
	want := strings.Repeat("x", 700)
	encoded, err := windows.UTF16FromString(want)
	if err != nil {
		t.Fatal(err)
	}
	var sizes []int
	got, err := processImageName(func(buffer []uint16, size *uint32) error {
		sizes = append(sizes, len(buffer))
		if len(buffer) < len(want) {
			return windows.ERROR_INSUFFICIENT_BUFFER
		}
		copy(buffer, encoded)
		*size = uint32(len(want))
		return nil
	})
	if err != nil || got != want || !slices.Equal(sizes, []int{512, 1024}) {
		t.Fatalf("got %d-char path, sizes %v, err %v", len(got), sizes, err)
	}
}

func TestProcessImageNameStopsAtMaximumBuffer(t *testing.T) {
	var sizes []int
	_, err := processImageName(func(buffer []uint16, _ *uint32) error {
		sizes = append(sizes, len(buffer))
		return windows.ERROR_INSUFFICIENT_BUFFER
	})
	if err != windows.ERROR_INSUFFICIENT_BUFFER || len(sizes) != 7 || sizes[0] != 512 || sizes[len(sizes)-1] != windows.MAX_LONG_PATH {
		t.Fatalf("buffer growth sizes %v, err %v", sizes, err)
	}
}
