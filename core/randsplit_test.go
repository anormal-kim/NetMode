package core

import (
	"bytes"
	"strconv"
	"testing"
	"time"
)

func TestRandomizedSplitVariesAndReassembles(t *testing.T) {
	hello := captureGoClientHello(t, "split.example")
	host, start, end, err := parseClientHelloSNI(hello)
	if err != nil || host != "split.example" {
		t.Fatalf("parseClientHelloSNI = %q, %v", host, err)
	}

	layouts := make(map[string]bool)
	counts := make(map[int]bool)
	jitterValues := make(map[time.Duration]bool)
	for run := 0; run < 60; run++ {
		chunks, delays := SplitHelloRandomized(hello, SplitOptions{Segments: 2, Delay: time.Millisecond, Randomize: true})
		if len(chunks) < 2 || len(chunks) > 4 {
			t.Fatalf("run %d: chunk count = %d, want 2-4", run, len(chunks))
		}
		if len(delays) != len(chunks)-1 {
			t.Fatalf("run %d: %d delays for %d chunks", run, len(delays), len(chunks))
		}
		var joined []byte
		sig := ""
		for i, chunk := range chunks {
			if len(chunk) == 0 {
				t.Fatalf("run %d: chunk %d is empty", run, i)
			}
			joined = append(joined, chunk...)
			sig += strconv.Itoa(len(chunk)) + ","
			if i > 0 {
				// v0.5.8: 1 ms base delay + 0-249 µs jitter (the old 0-2 ms
				// jitter that added up to ~3 ms per connection is gone).
				if delays[i-1] < time.Millisecond || delays[i-1] >= time.Millisecond+250*time.Microsecond {
					t.Fatalf("run %d: delay %d = %s, want 1 ms + 0-249 µs jitter", run, i-1, delays[i-1])
				}
				jitterValues[delays[i-1]-time.Millisecond] = true
			}
		}
		if !bytes.Equal(joined, hello) {
			t.Fatalf("run %d: chunks do not reassemble into the original ClientHello", run)
		}
		firstCut := len(chunks[0])
		if firstCut <= start || firstCut >= end {
			t.Fatalf("run %d: first cut %d outside SNI span [%d,%d)", run, firstCut, start, end)
		}
		layouts[sig] = true
		counts[len(chunks)] = true
	}
	if len(layouts) < 10 {
		t.Fatalf("only %d distinct split layouts in 60 runs; randomization is not varying", len(layouts))
	}
	if len(counts) < 2 {
		t.Fatalf("chunk counts never varied: %v", counts)
	}
	if len(jitterValues) < 2 {
		t.Fatalf("timing jitter never varied: %v", jitterValues)
	}
	// The old 0-2 ms jitter is gone: no gap may exceed 1.25 ms with the 1 ms
	// default delay, while the base delay itself is untouched.
	for d := range jitterValues {
		if d >= 250*time.Microsecond {
			t.Fatalf("jitter %s is not sub-millisecond (v0.5.8 caps it at 249 µs)", d)
		}
	}
}

func TestRandomizedSplitDisabledIsDeterministic(t *testing.T) {
	hello := captureGoClientHello(t, "split.example")
	want := SplitHello(hello, 2)
	opts := SplitOptions{Segments: 2, Delay: 2 * time.Millisecond}
	for run := 0; run < 20; run++ {
		chunks, delays := SplitHelloWithOptions(hello, opts)
		if len(chunks) != len(want) {
			t.Fatalf("run %d: %d chunks, want deterministic %d", run, len(chunks), len(want))
		}
		for i := range chunks {
			if !bytes.Equal(chunks[i], want[i]) {
				t.Fatalf("run %d: chunk %d differs from the deterministic split", run, i)
			}
		}
		for i, d := range delays {
			if d != 2*time.Millisecond {
				t.Fatalf("run %d: delay %d = %s, want fixed 2ms", run, i, d)
			}
		}
	}

	// The same options with Randomize on do vary between connections.
	layouts := make(map[string]bool)
	for run := 0; run < 40; run++ {
		chunks, _ := SplitHelloWithOptions(hello, SplitOptions{Segments: 2, Delay: 2 * time.Millisecond, Randomize: true})
		sig := ""
		for _, chunk := range chunks {
			sig += strconv.Itoa(len(chunk)) + ","
		}
		layouts[sig] = true
	}
	if len(layouts) < 5 {
		t.Fatalf("randomized split produced only %d layouts in 40 runs", len(layouts))
	}
}

func TestRandomizedSplitSplitConnAndWriteSplitHello(t *testing.T) {
	hello := captureGoClientHello(t, "split.example")

	var buf bytes.Buffer
	if err := WriteSplitHello(&buf, hello, SplitOptions{Segments: 2, Randomize: true}); err != nil {
		t.Fatalf("WriteSplitHello: %v", err)
	}
	if !bytes.Equal(buf.Bytes(), hello) {
		t.Fatal("WriteSplitHello changed the ClientHello bytes")
	}

	rec := &recordingConn{}
	sc := NewSplitConn(rec, SplitOptions{Segments: 2, Randomize: true})
	n, err := sc.Write(hello)
	if err != nil || n != len(hello) {
		t.Fatalf("SplitConn.Write = %d, %v; want %d, nil", n, err, len(hello))
	}
	writes := rec.snapshot()
	if len(writes) < 2 || len(writes) > 4 {
		t.Fatalf("SplitConn wrote %d chunks, want 2-4", len(writes))
	}
	if !bytes.Equal(bytes.Join(writes, nil), hello) {
		t.Fatal("SplitConn chunks do not reassemble into the original ClientHello")
	}

	if _, err := sc.Write([]byte("tail")); err != nil {
		t.Fatalf("second write: %v", err)
	}
	writes = rec.snapshot()
	if got := string(writes[len(writes)-1]); got != "tail" {
		t.Fatalf("post-split write = %q, want %q", got, "tail")
	}
}
