package bencode_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stefanovazzocell/bencode"
)

// TestStringParserIntOverflowNoPanic verifies that a huge declared string length
// does not overflow sp.i or panic with slice bounds out of range.
func TestStringParserIntOverflowNoPanic(t *testing.T) {
	cases := []string{
		fmt.Sprintf("%d:a", math.MaxInt),
		fmt.Sprintf("%d:abcdef", math.MaxInt-1),
		"9223372036854775807:a",
		"9223372036854775806:ab",
	}
	for _, tc := range cases {
		t.Run(tc, func(t *testing.T) {
			if _, err := bencode.NewParserFromString(tc).AsString(); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("AsString(%q): expected io.ErrUnexpectedEOF, got %v", tc, err)
			}
			if _, err := bencode.NewParserFromString(tc).AsInterface(); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("AsInterface(%q): expected io.ErrUnexpectedEOF, got %v", tc, err)
			}
		})
	}
}

// TestDecoderMaxDepth verifies default and configurable recursion depth limits
// for both stringParser and readerParser.
func TestDecoderMaxDepth(t *testing.T) {
	makeNestedList := func(depth int) string {
		return strings.Repeat("l", depth) + strings.Repeat("e", depth)
	}
	makeNestedDict := func(depth int) string {
		return strings.Repeat("d1:a", depth) + "i1e" + strings.Repeat("e", depth)
	}

	// Test custom maxDepth on both parsers
	for _, tc := range []struct {
		name    string
		input   string
		max     int
		wantErr error
	}{
		{"list at limit", makeNestedList(5), 5, nil},
		{"list over limit", makeNestedList(6), 5, bencode.ErrMaxDepthExceeded},
		{"dict at limit", makeNestedDict(5), 5, nil},
		{"dict over limit", makeNestedDict(6), 5, bencode.ErrMaxDepthExceeded},
		{"default limit list ok", makeNestedList(bencode.DefaultMaxDepth), 0, nil},
		{"default limit list exceeded", makeNestedList(bencode.DefaultMaxDepth + 1), 0, bencode.ErrMaxDepthExceeded},
		{"deeply nested unclosed lists", strings.Repeat("l", 50000), 0, bencode.ErrMaxDepthExceeded},
		{"negative maxDepth uses default", makeNestedList(5), -1, nil},
	} {
		t.Run("stringParser/"+tc.name, func(t *testing.T) {
			p := bencode.NewParserFromString(tc.input).SetMaxDepth(tc.max)
			_, err := p.AsInterface()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err %v, want %v", err, tc.wantErr)
			}
		})
		t.Run("readerParser/"+tc.name, func(t *testing.T) {
			p := bencode.NewParserFromReader(strings.NewReader(tc.input)).SetMaxDepth(tc.max)
			_, err := p.AsInterface()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// TestEncoderMaxDepth verifies default and configurable recursion depth limits
// as well as cyclic data structures in the encoder.
func TestEncoderMaxDepth(t *testing.T) {
	makeNestedSlice := func(depth int) []interface{} {
		cur := []interface{}{}
		for i := 1; i < depth; i++ {
			cur = []interface{}{cur}
		}
		return cur
	}
	makeNestedMap := func(depth int) map[string]interface{} {
		cur := map[string]interface{}{"v": 1}
		for i := 1; i < depth; i++ {
			cur = map[string]interface{}{"a": cur}
		}
		return cur
	}

	if _, err := bencode.NewEncoderFromSliceWithMaxDepth(makeNestedSlice(5), 5); err != nil {
		t.Fatalf("slice at limit failed: %v", err)
	}
	if _, err := bencode.NewEncoderFromSliceWithMaxDepth(makeNestedSlice(6), 5); !errors.Is(err, bencode.ErrMaxDepthExceeded) {
		t.Fatalf("slice over limit: got %v, want ErrMaxDepthExceeded", err)
	}
	if _, err := bencode.NewEncoderFromMapWithMaxDepth(makeNestedMap(5), 5); err != nil {
		t.Fatalf("map at limit failed: %v", err)
	}
	if _, err := bencode.NewEncoderFromMapWithMaxDepth(makeNestedMap(6), 5); !errors.Is(err, bencode.ErrMaxDepthExceeded) {
		t.Fatalf("map over limit: got %v, want ErrMaxDepthExceeded", err)
	}
	if _, err := bencode.NewEncoderFromInterfaceWithMaxDepth(makeNestedSlice(6), 5); !errors.Is(err, bencode.ErrMaxDepthExceeded) {
		t.Fatalf("interface over limit: got %v, want ErrMaxDepthExceeded", err)
	}
	if _, err := bencode.NewEncoderFromInterfaceWithMaxDepth(makeNestedSlice(3), -1); err != nil {
		t.Fatalf("negative maxDepth should fall back to default: %v", err)
	}

	// Cyclic structures must not stack-overflow
	cyclicSlice := []interface{}{nil}
	cyclicSlice[0] = cyclicSlice
	if _, err := bencode.NewEncoderFromSlice(cyclicSlice); !errors.Is(err, bencode.ErrMaxDepthExceeded) {
		t.Fatalf("cyclic slice: got %v, want ErrMaxDepthExceeded", err)
	}

	cyclicMap := map[string]interface{}{}
	cyclicMap["self"] = cyclicMap
	if _, err := bencode.NewEncoderFromMap(cyclicMap); !errors.Is(err, bencode.ErrMaxDepthExceeded) {
		t.Fatalf("cyclic map: got %v, want ErrMaxDepthExceeded", err)
	}
}

// TestReaderParserNoEagerAllocation verifies that a truncated input claiming MaxStringLength
// returns io.ErrUnexpectedEOF without eagerly allocating ~8 MiB.
func TestReaderParserNoEagerAllocation(t *testing.T) {
	truncated := fmt.Sprintf("%d:abc", bencode.MaxStringLength)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	_, err := bencode.NewParserFromReader(strings.NewReader(truncated)).AsString()
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected io.ErrUnexpectedEOF, got %v", err)
	}

	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	if allocated > 512*1024 {
		t.Fatalf("truncated input allocated %d bytes (expected < 512 KiB, no eager 8 MiB alloc)", allocated)
	}

	// Length above MaxStringLength still returns ErrLargeStringLen
	tooBig := fmt.Sprintf("%d:abc", bencode.MaxStringLength+1)
	if _, err := bencode.NewParserFromReader(strings.NewReader(tooBig)).AsString(); !errors.Is(err, bencode.ErrLargeStringLen) {
		t.Fatalf("expected ErrLargeStringLen, got %v", err)
	}
}

// TestReaderParserLiveStreamNoHang verifies that readerParser returns immediately
// on a live stream (io.Pipe) once a complete bencode value has been sent, without
// waiting for 1024 bytes or EOF.
func TestReaderParserLiveStreamNoHang(t *testing.T) {
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()

	parser := bencode.NewParserFromReader(pr)

	done := make(chan error, 1)
	go func() {
		// Write two messages sequentially without closing the pipe
		if _, err := pw.Write([]byte("d3:agei35e4:name5:Alicee")); err != nil {
			done <- err
			return
		}
		if _, err := pw.Write([]byte("i42e")); err != nil {
			done <- err
			return
		}
		done <- nil
	}()

	resCh := make(chan error, 1)
	go func() {
		dict, err := parser.AsDict()
		if err != nil {
			resCh <- fmt.Errorf("AsDict failed: %w", err)
			return
		}
		want := map[string]interface{}{"age": 35, "name": "Alice"}
		if !reflect.DeepEqual(dict, want) {
			resCh <- fmt.Errorf("AsDict got %v, want %v", dict, want)
			return
		}
		n, err := parser.AsInt()
		if err != nil {
			resCh <- fmt.Errorf("AsInt failed: %w", err)
			return
		}
		if n != 42 {
			resCh <- fmt.Errorf("AsInt got %d, want 42", n)
			return
		}
		resCh <- nil
	}()

	select {
	case err := <-resCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("readerParser hung on live io.Pipe stream")
	}
	if err := <-done; err != nil {
		t.Fatalf("writer failed: %v", err)
	}
}

// oneByteReader returns at most 1 byte per Read call, exercising short-read handling.
type oneByteReader struct {
	data []byte
	pos  int
}

func (r *oneByteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = r.data[r.pos]
	r.pos++
	return 1, nil
}

// TestReaderParserShortReads verifies that valid readers returning 1 byte at a time
// succeed even for messages much longer than maxEmptyReads (100).
func TestReaderParserShortReads(t *testing.T) {
	payload := strings.Repeat("abcdefghij", 250) // 2500 bytes
	encoded := fmt.Sprintf("d3:numi-9223372036854775808e3:str%d:%se", len(payload), payload)

	got, err := bencode.NewParserFromReader(&oneByteReader{data: []byte(encoded)}).AsDict()
	if err != nil {
		t.Fatalf("oneByteReader failed: %v", err)
	}
	want := map[string]interface{}{
		"num": math.MinInt64,
		"str": payload,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// eofOnFinalByteReader returns (n, finalErr) on the last chunk of data.
type eofOnFinalByteReader struct {
	data     []byte
	pos      int
	finalErr error
}

func (r *eofOnFinalByteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, r.finalErr
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	if r.pos >= len(r.data) {
		return n, r.finalErr
	}
	return n, nil
}

// TestReaderParserFinalByteEOFAndError verifies that:
// 1. Returning (n, io.EOF) on the final byte of a string succeeds.
// 2. Returning (n, nonEOFErr) on the final byte of a string returns nonEOFErr (not swallowed).
func TestReaderParserFinalByteEOFAndError(t *testing.T) {
	payload := strings.Repeat("x", 2048) // larger than internal 1024-byte buffer
	encoded := fmt.Sprintf("%d:%s", len(payload), payload)

	// (n, io.EOF) on final byte must succeed
	got, err := bencode.NewParserFromReader(&eofOnFinalByteReader{
		data:     []byte(encoded),
		finalErr: io.EOF,
	}).AsString()
	if err != nil {
		t.Fatalf("expected success on (n, io.EOF), got err: %v", err)
	}
	if got != payload {
		t.Fatalf("payload mismatch: got len %d, want %d", len(got), len(payload))
	}

	// (n, customErr) on final byte must NOT be swallowed
	customErr := errors.New("read failed on last chunk")
	if _, err := bencode.NewParserFromReader(&eofOnFinalByteReader{
		data:     []byte(encoded),
		finalErr: customErr,
	}).AsString(); !errors.Is(err, customErr) {
		t.Fatalf("expected customErr, got %v", err)
	}
}

// negativeAfterPrefixReader returns prefix bytes first, then (-1, nil).
type negativeAfterPrefixReader struct {
	prefix []byte
	sent   bool
}

func (r *negativeAfterPrefixReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, r.prefix), nil
	}
	return -1, nil
}

// TestReaderParserNegativeReadInReadString verifies panic(ErrNegativeRead) in readString.
func TestReaderParserNegativeReadInReadString(t *testing.T) {
	defer func() {
		r := recover()
		if r != bencode.ErrNegativeRead {
			t.Fatalf("expected panic ErrNegativeRead, got %v", r)
		}
	}()
	// Length 2048 > bufferSize so readString enters the streaming loop and hits negative Read
	_, _ = bencode.NewParserFromReader(&negativeAfterPrefixReader{
		prefix: []byte("2048:abc"),
	}).AsString()
}

// TestEncoderSortedDictKeys verifies BEP 3 lexicographical key sorting in encoder.
func TestEncoderSortedDictKeys(t *testing.T) {
	m := map[string]interface{}{
		"z":  1,
		"a":  2,
		"B":  3,
		"10": 4,
		"2":  5,
		"":   6,
		"nested": map[string]interface{}{
			"zebra": 1,
			"alpha": 2,
		},
	}
	want := "d0:i6e2:10i4e1:2i5e1:Bi3e1:ai2e6:nestedd5:alphai2e5:zebrai1ee1:zi1ee"

	// Repeat many times to ensure Go's randomized map iteration never affects output
	for i := 0; i < 100; i++ {
		enc, err := bencode.NewEncoderFromMap(m)
		if err != nil {
			t.Fatalf("iteration %d: unexpected error: %v", i, err)
		}
		if enc.String() != want {
			t.Fatalf("iteration %d: got %q, want %q", i, enc.String(), want)
		}
	}

	// Verify complexMap encodes deterministically and round-trips
	enc, err := bencode.NewEncoderFromInterface(complexMap)
	if err != nil {
		t.Fatalf("complexMap encode failed: %v", err)
	}
	for i := 0; i < 50; i++ {
		enc2, err := bencode.NewEncoderFromInterface(complexMap)
		if err != nil {
			t.Fatalf("complexMap encode failed: %v", err)
		}
		if !bytes.Equal(enc.Bytes(), enc2.Bytes()) {
			t.Fatalf("non-deterministic map encoding: %q vs %q", enc.String(), enc2.String())
		}
	}
}

// TestCanonicalBEP3NumbersAndDuplicateKeys verifies strict BEP 3 integer/length
// validation and duplicate dictionary key rejection on both parsers.
func TestCanonicalBEP3NumbersAndDuplicateKeys(t *testing.T) {
	invalidNumbers := []string{
		"i+0e",
		"i+1e",
		"i-0e",
		"i00e",
		"i01e",
		"i-01e",
		"i-e",
		"ie",
		"i 1e",
		"i1 e",
		"i99999999999999999999999999999e",
		"+0:",
		"+1:a",
		"-0:",
		"00:",
		"01:a",
		"02:ab",
	}

	for _, tc := range invalidNumbers {
		t.Run("invalid/"+tc, func(t *testing.T) {
			if _, err := bencode.NewParserFromString(tc).AsInterface(); err == nil {
				t.Fatalf("stringParser accepted non-canonical input %q", tc)
			}
			if _, err := bencode.NewParserFromReader(strings.NewReader(tc)).AsInterface(); err == nil {
				t.Fatalf("readerParser accepted non-canonical input %q", tc)
			}
		})
	}

	// Duplicate dictionary keys
	dupCases := []string{
		"d1:ai1e1:ai2ee",
		"d1:ai1e1:bi2e1:ai3ee",
		"d1:xd1:ai1e1:ai2eee",
	}
	for _, tc := range dupCases {
		t.Run("dup/"+tc, func(t *testing.T) {
			if _, err := bencode.NewParserFromString(tc).AsDict(); !errors.Is(err, bencode.ErrDuplicateKey) {
				t.Fatalf("stringParser(%q): got %v, want ErrDuplicateKey", tc, err)
			}
			if _, err := bencode.NewParserFromReader(strings.NewReader(tc)).AsDict(); !errors.Is(err, bencode.ErrDuplicateKey) {
				t.Fatalf("readerParser(%q): got %v, want ErrDuplicateKey", tc, err)
			}
		})
	}
}
