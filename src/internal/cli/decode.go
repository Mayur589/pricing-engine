package cli

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"time"

	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/cockroachdb/apd/v3"
)

const (
	schemaVersion = 1
	// MaxDatasetBytes bounds the size of each v1 startup data file.
	MaxDatasetBytes = 16 * 1024 * 1024
)

// InputError describes a JSON input failure at a JSON Pointer.
type InputError struct {
	Code    string
	Path    string
	Message string
}

func (err *InputError) Error() string {
	if err.Path == "" {
		return err.Code + ": " + err.Message
	}
	return err.Code + " at " + err.Path + ": " + err.Message
}

func inputError(code, path, format string, args ...any) error {
	return &InputError{Code: code, Path: path, Message: fmt.Sprintf(format, args...)}
}

func checkJSONObject(data []byte, code string) error {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	first, err := decoder.ReadToken()
	if err != nil {
		return decodeError(code, err)
	}
	if first.Kind() != '{' {
		return inputError(code, "", "expected a JSON object")
	}
	var nullPath string
	for decoder.StackDepth() > 0 {
		token, err := decoder.ReadToken()
		if err != nil {
			return decodeError(code, err)
		}
		if token.Kind() == 'n' && nullPath == "" {
			nullPath = string(decoder.StackPointer())
		}
	}
	if _, err := decoder.ReadToken(); !errors.Is(err, io.EOF) {
		return inputError("INVALID_JSON", "", "expected exactly one JSON value")
	}
	if nullPath != "" {
		return inputError(code, nullPath, "null is not permitted")
	}
	return nil
}

func decodeStrict(data []byte, target any, code string) error {
	if err := json.Unmarshal(data, target, json.RejectUnknownMembers(true)); err != nil {
		return decodeError(code, err)
	}
	return nil
}

func decodeDataset(data []byte, target any, code string) error {
	if len(data) > MaxDatasetBytes {
		return inputError(code, "", "file exceeds %d bytes", MaxDatasetBytes)
	}
	if err := checkJSONObject(data, code); err != nil {
		return err
	}
	return decodeStrict(data, target, code)
}

func decodeError(code string, err error) error {
	var syntax *jsontext.SyntacticError
	if errors.As(err, &syntax) {
		return inputError("INVALID_JSON", string(syntax.JSONPointer), "%v", syntax)
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return inputError("INVALID_JSON", "", "incomplete JSON input")
	}
	var semantic *json.SemanticError
	if errors.As(err, &semantic) {
		return inputError(code, string(semantic.JSONPointer), "%v", semantic)
	}
	return inputError(code, "", "%v", err)
}

func checkVersion(version int, code string) error {
	if version != schemaVersion {
		return inputError(code, "/schemaVersion", "expected schema version %d", schemaVersion)
	}
	return nil
}

var identifiers = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)
var currencies = regexp.MustCompile(`^[A-Z]{3}$`)
var utcTimestamps = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)

func checkID(value, code, path string) error {
	if !identifiers.MatchString(value) {
		return inputError(code, path, "expected 1 to 80 ASCII identifier characters")
	}
	return nil
}

func indexPath(path string, index int) string {
	return path + "/" + strconv.Itoa(index)
}

type jsonDecimal struct{ Decimal *apd.Decimal }

func (value *jsonDecimal) UnmarshalText(text []byte) error {
	decimal, err := bond.ParseDecimal(string(text))
	value.Decimal = decimal
	return err
}

type jsonDate struct{ Date bond.Date }

func (value *jsonDate) UnmarshalText(text []byte) error {
	date, err := bond.ParseDate(string(text))
	value.Date = date
	return err
}

type jsonTimestamp struct{ Time time.Time }

func (value *jsonTimestamp) UnmarshalText(text []byte) error {
	if !utcTimestamps.Match(text) {
		return fmt.Errorf("expected an RFC 3339 UTC timestamp ending in Z")
	}
	timestamp, err := time.Parse(time.RFC3339Nano, string(text))
	value.Time = timestamp
	return err
}

func (value *jsonDate) optional() *bond.Date {
	if value == nil {
		return nil
	}
	return &value.Date
}

func (value *jsonDecimal) optional() *apd.Decimal {
	if value == nil {
		return nil
	}
	return value.Decimal
}
