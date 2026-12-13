package bencode

import (
	"bytes"
	"errors"
	"io"
)

const (
	bufferSize      = 1024
	minBufferSize   = 22 // The minimum buffer size to ~ store a number
	maxEmptyReads   = 100
	MaxStringLength = 2 << 22 // ~ 8MB
)

var (
	// Only called by panic() when n, _ = io.Reader.Read(); n < 0
	ErrNegativeRead = errors.New("readerParser: reader returned a negative read")
	// Error returned if a string length is larger than 8MB (to avoid this use stringParser instead)
	ErrLargeStringLen = errors.New("readerParser: string length are limited to ~8MB for security reasons")
)

// A bencode reader that uses an io.Reader as source
type readerParser struct {
	buffer [bufferSize]byte
	reader io.Reader
	s, e   int
}

// Returns the length of the buffer
func (rp *readerParser) buffered() int {
	return rp.e - rp.s
}

// Fills the buffer with at least one new byte from the underlying reader.
func (rp *readerParser) fill() error {
	b := rp.buffered()
	if b == bufferSize {
		return nil // Already full
	}
	// Shift unread bytes to the start of the buffer
	if b > 0 {
		copy(rp.buffer[:], rp.buffer[rp.s:rp.e])
		rp.e = b
	} else {
		rp.e = 0
	}
	rp.s = 0
	// Read new data
	for emptyReads := 0; emptyReads < maxEmptyReads; {
		n, err := rp.reader.Read(rp.buffer[rp.e:])
		if n < 0 {
			panic(ErrNegativeRead)
		}
		rp.e += n
		if n > 0 {
			return nil
		}
		if err != nil {
			return err
		}
		emptyReads++
	}
	return io.ErrNoProgress
}

// Returns the next byte
func (rp *readerParser) readByte() (byte, error) {
	// Try to buffer value
	if rp.buffered() < 1 {
		if err := rp.fill(); err != nil {
			return 0, err
		} // else we have at least 1 item in the buffer
	}
	// Read from buffer
	rp.s++
	return rp.buffer[rp.s-1], nil
}

// Backtracks by 1 byte
//
// MUST only be called at most once immediately following a call to nextByte()
func (rp *readerParser) undoReadByte() {
	rp.s--
	if rp.s < 0 {
		panic("readerParser: invalid undoReadByte")
	}
}

// Reads a number until an end byte
func (rp *readerParser) readIntTo(separator byte) (int, error) {
	for {
		if index := bytes.IndexByte(rp.buffer[rp.s:rp.e], separator); index != -1 {
			n, err := parseCanonicalInt(string(rp.buffer[rp.s : rp.s+index]))
			if err != nil {
				return 0, err
			}
			rp.s += index + 1
			return n, nil
		}
		if rp.buffered() >= minBufferSize {
			return 0, ErrInvalidInt
		}
		if err := rp.fill(); err != nil {
			if err == io.EOF {
				return 0, io.ErrUnexpectedEOF
			}
			return 0, err
		}
	}
}

// Returns a string of a given length
func (rp *readerParser) readString(length int) (string, error) {
	if length < 0 {
		return "", ErrInvalidStringLen
	}
	// Check if length is reasonable
	if length > MaxStringLength {
		return "", ErrLargeStringLen
	}
	// Try to get from buffer
	lb := rp.buffered()
	if lb >= length {
		s := string(rp.buffer[rp.s : rp.s+length])
		rp.s += length
		return s, nil
	}
	// Read incrementally in chunks to avoid eager allocation on truncated inputs
	initCap := length
	if initCap > bufferSize {
		initCap = bufferSize
	}
	out := make([]byte, 0, initCap)
	// Fetch beginning from buffer
	if lb > 0 {
		out = append(out, rp.buffer[rp.s:rp.e]...)
	}
	rp.s = 0
	rp.e = 0
	// Fetch rest dynamically using rp.buffer as scratch space
	emptyReads := 0
	for len(out) < length {
		toRead := length - len(out)
		if toRead > bufferSize {
			toRead = bufferSize
		}
		n, err := rp.reader.Read(rp.buffer[:toRead])
		if n < 0 {
			panic(ErrNegativeRead)
		}
		if n > 0 {
			out = append(out, rp.buffer[:n]...)
			emptyReads = 0
		}
		if len(out) == length && (err == nil || err == io.EOF) {
			return string(out), nil
		}
		if err != nil {
			if err == io.EOF {
				return "", io.ErrUnexpectedEOF
			}
			return "", err
		}
		if n == 0 {
			emptyReads++
			if emptyReads >= maxEmptyReads {
				return "", io.ErrNoProgress
			}
		}
	}
	return string(out), nil
}

// Returns a bencode decoder from a given reader
func NewParserFromReader(reader io.Reader) *decoder {
	return &decoder{
		bencodeReader: &readerParser{
			buffer: [bufferSize]byte{},
			reader: reader,
			s:      0,
			e:      0,
		},
		maxDepth: DefaultMaxDepth,
	}
}
