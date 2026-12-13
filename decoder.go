package bencode

import (
	"errors"
	"strconv"
)

const (
	// DefaultMaxDepth is the default maximum nesting depth for lists and dictionaries.
	DefaultMaxDepth = 1000
)

var (
	// Error for when the user tries to read a specific type of bencode
	// but the bencode doesn't provide that type
	ErrInvalidType = errors.New("invalid bencode output type")
	// Error indicating an invalid string length such as "-1:"
	ErrInvalidStringLen = errors.New("invalid bencode: string length can't be negative")
	// Error indicating an integer or string length is not in canonical BEP 3 format
	ErrInvalidInt = errors.New("invalid bencode: non-canonical integer")
	// Error indicating a dictionary contains duplicate keys
	ErrDuplicateKey = errors.New("invalid bencode: duplicate dictionary key")
	// Error indicating nesting depth exceeded the configured maximum
	ErrMaxDepthExceeded = errors.New("invalid bencode: maximum nesting depth exceeded")
)

// parseCanonicalInt parses a BEP 3 canonical base-10 integer string.
// Rejects empty strings, leading '+', '-0', leading zeros (e.g. "01", "-01"),
// and non-digit characters.
func parseCanonicalInt(s string) (int, error) {
	if len(s) == 0 {
		return 0, ErrInvalidInt
	}
	start := 0
	if s[0] == '-' {
		if len(s) == 1 || s[1] == '0' {
			return 0, ErrInvalidInt
		}
		start = 1
	} else if s[0] == '0' && len(s) > 1 {
		return 0, ErrInvalidInt
	}
	for i := start; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, ErrInvalidInt
		}
	}
	return strconv.Atoi(s)
}

// A generic bencode reader interface
type bencodeReader interface {
	// Returns the next byte
	readByte() (byte, error)
	// Backtracks by 1 byte
	//
	// MUST only be called at most once immediately following a call to nextByte()
	undoReadByte()
	// Reads a number until an end byte
	readIntTo(separator byte) (int, error)
	// Returns a string of a given length
	readString(length int) (string, error)
}

// A bencode decoder
type decoder struct {
	bencodeReader
	maxDepth int
}

// SetMaxDepth sets the maximum nesting depth allowed for lists and dictionaries.
// If maxDepth <= 0, DefaultMaxDepth is used.
func (d *decoder) SetMaxDepth(maxDepth int) *decoder {
	if maxDepth <= 0 {
		d.maxDepth = DefaultMaxDepth
	} else {
		d.maxDepth = maxDepth
	}
	return d
}

func (d *decoder) effectiveMaxDepth() int {
	if d.maxDepth <= 0 {
		return DefaultMaxDepth
	}
	return d.maxDepth
}

// Reads a single integer from the decoder.
func (d *decoder) AsInt() (int, error) {
	if b, err := d.readByte(); err != nil {
		return 0, err
	} else if b != 'i' {
		return 0, ErrInvalidType
	}
	return d.readIntTo('e')
}

// Reads a single string from the decoder.
func (d *decoder) AsString() (string, error) {
	length, err := d.readIntTo(':')
	if err != nil {
		return "", err
	}
	if length < 0 {
		return "", ErrInvalidStringLen
	}
	return d.readString(length)
}

// Reads a single list from the decoder.
// Assumes that the first 'l' has been read.
func (d *decoder) asList(depth int) ([]interface{}, error) {
	if depth > d.effectiveMaxDepth() {
		return nil, ErrMaxDepthExceeded
	}
	list := []interface{}{}
	for {
		// Read type
		t, err := d.readByte()
		if err != nil {
			return list, err
		}
		if t == 'e' {
			break
		}
		// Read object
		obj, err := d.asInterface(t, depth)
		if err != nil {
			return list, err
		}
		// Add to list
		list = append(list, obj)
	}
	return list, nil
}

// Reads a single list from the decoder.
func (d *decoder) AsList() ([]interface{}, error) {
	if b, err := d.readByte(); err != nil {
		return nil, err
	} else if b != 'l' {
		return nil, ErrInvalidType
	}
	return d.asList(1)
}

// Reads a single dictionary from the decoder.
// Assumes that the first 'd' has been read.
func (d *decoder) asDict(depth int) (map[string]interface{}, error) {
	if depth > d.effectiveMaxDepth() {
		return nil, ErrMaxDepthExceeded
	}
	dict := map[string]interface{}{}
	for {
		// Check if end
		if t, err := d.readByte(); err != nil {
			return dict, err
		} else if t == 'e' {
			break
		}
		d.undoReadByte()
		// Read key
		key, err := d.AsString()
		if err != nil {
			return dict, err
		}
		if _, exists := dict[key]; exists {
			return dict, ErrDuplicateKey
		}
		// Read value's type
		t, err := d.readByte()
		if err != nil {
			return dict, err
		}
		// Read value
		value, err := d.asInterface(t, depth)
		if err != nil {
			return dict, err
		}
		// Add to map
		dict[key] = value
	}
	return dict, nil
}

// Reads a single dictionary from the decoder.
func (d *decoder) AsDict() (map[string]interface{}, error) {
	if b, err := d.readByte(); err != nil {
		return nil, err
	} else if b != 'd' {
		return nil, ErrInvalidType
	}
	return d.asDict(1)
}

// Reads from the decoder and returns an interface.
// Expects a type byte to be provided.
func (d *decoder) asInterface(t byte, depth int) (interface{}, error) {
	if t == 'i' {
		return d.readIntTo('e')
	} else if t == 'l' {
		return d.asList(depth + 1)
	} else if t == 'd' {
		return d.asDict(depth + 1)
	}
	d.undoReadByte()
	return d.AsString()
}

// Reads from the decoder and returns an interface.
func (d *decoder) AsInterface() (interface{}, error) {
	t, err := d.readByte()
	if err != nil {
		return nil, err
	}
	return d.asInterface(t, 0)
}
