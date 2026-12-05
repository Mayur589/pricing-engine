package cli

import (
	"bufio"
	"errors"
	"io"
)

func runSerialBatch(engine dispatcher, input io.Reader, stdout, stderr io.Writer) int {
	reader := jsonlReader{input: bufio.NewReaderSize(input, 32*1024)}
	status := 0
	for lineNumber := 1; ; lineNumber++ {
		row, oversized, err := reader.next()
		if errors.Is(err, io.EOF) {
			return status
		}
		if err != nil {
			return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "read batch line %d: %v", lineNumber, err))
		}
		var envelope responseEnvelope
		var diagnostic error
		if oversized {
			envelope, diagnostic = errorEnvelope(Request{}, inputError("ROW_TOO_LARGE", "", "batch row exceeds %d bytes", maxRequestBytes))
		} else {
			envelope, diagnostic = engine.dispatch(row)
		}
		envelope.LineNumber = lineNumber
		rowStatus := writeResponse(stdout, stderr, envelope, diagnostic)
		if rowStatus == 2 {
			return rowStatus
		}
		status = max(status, rowStatus)
	}
}

type jsonlReader struct {
	input *bufio.Reader
	row   []byte
}

// next returns one physical line. It reuses the row buffer and consumes an
// oversized line through its delimiter before reporting it to the caller.
func (reader *jsonlReader) next() ([]byte, bool, error) {
	reader.row = reader.row[:0]
	oversized := false
	for {
		fragment, readErr := reader.input.ReadSlice('\n')
		switch readErr {
		case nil:
			fragment = fragment[:len(fragment)-1]
		case io.EOF:
			if len(fragment) == 0 && len(reader.row) == 0 && !oversized {
				return nil, false, io.EOF
			}
		case bufio.ErrBufferFull:
			// Continue reading the same physical line.
		default:
			return nil, false, readErr
		}
		if !oversized {
			// Allow one extra retained byte for the CR of a CRLF delimiter.
			if len(reader.row)+len(fragment) > maxRequestBytes+1 {
				oversized = true
				reader.row = reader.row[:0]
			} else {
				reader.row = append(reader.row, fragment...)
			}
		}
		if readErr == bufio.ErrBufferFull {
			continue
		}
		if readErr == nil && len(reader.row) > 0 && reader.row[len(reader.row)-1] == '\r' {
			reader.row = reader.row[:len(reader.row)-1]
		}
		if oversized || len(reader.row) > maxRequestBytes {
			return nil, true, nil
		}
		return reader.row, false, nil
	}
}
