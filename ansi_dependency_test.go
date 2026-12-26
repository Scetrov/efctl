package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestANSIDecodeSequenceParameterOverflow(t *testing.T) {
	for _, prefix := range []string{"\x1b[", "\x9b", "\x1bP", "\x90"} {
		for _, separator := range []string{";", ":"} {
			t.Run(prefix+separator, func(t *testing.T) {
				p := ansi.NewParser()
				p.SetParamsSize(1)
				input := prefix + strings.Repeat("1"+separator, 4) + "2m"
				if prefix == "\x1bP" || prefix == "\x90" {
					input += "data\x1b\\"
				}
				seq, width, n, state := ansi.DecodeSequence(input, ansi.NormalState, p)
				if seq != input || width != 0 || n != len(input) || state != ansi.NormalState {
					t.Fatalf("decode = (%q, %d, %d, %d), want complete control sequence", seq, width, n, state)
				}
			})
		}
	}
}
