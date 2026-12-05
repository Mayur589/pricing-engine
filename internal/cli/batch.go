package cli

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"sync"
)

type batchJob struct {
	row     []byte
	outcome chan batchOutcome
}

type batchOutcome struct {
	envelope   responseEnvelope
	diagnostic error
}

type batchSlot struct {
	lineNumber int
	outcome    <-chan batchOutcome
	readErr    error
}

func batchWindow(workers int) int { return max(8, 4*workers) }

// runBatch owns input so a fatal output error can interrupt a blocked read.
func runBatch(input io.ReadCloser, workers int, dispatch func([]byte) (responseEnvelope, error), stdout, stderr io.Writer) int {
	window := batchWindow(workers)
	inFlight := make(chan struct{}, window)
	ordered := make(chan batchSlot, window)
	jobs := make(chan batchJob)
	stop := make(chan struct{})
	var running sync.WaitGroup
	for range workers {
		running.Go(func() {
			for {
				select {
				case <-stop:
					return
				case job, open := <-jobs:
					if !open {
						return
					}
					envelope, diagnostic := dispatch(job.row)
					job.outcome <- batchOutcome{envelope, diagnostic}
				}
			}
		})
	}
	running.Go(func() {
		defer close(jobs)
		defer close(ordered)
		readBatch(input, stop, inFlight, ordered, jobs)
	})
	status := emitBatch(ordered, inFlight, stdout, stderr)
	close(stop)
	_ = input.Close()
	running.Wait()
	return status
}

func readBatch(input io.Reader, stop <-chan struct{}, inFlight chan struct{}, ordered chan<- batchSlot, jobs chan<- batchJob) {
	reader := jsonlReader{input: bufio.NewReaderSize(input, 32*1024)}
	for lineNumber := 1; ; lineNumber++ {
		// Reserve space before reading so queued work and completed results share
		// the same bound, even if the emitter is waiting for an early row.
		select {
		case <-stop:
			return
		case inFlight <- struct{}{}:
		}
		row, oversized, err := reader.next()
		if errors.Is(err, io.EOF) {
			<-inFlight
			return
		}
		if err != nil {
			// Report the read failure after emitting every complete preceding row.
			ordered <- batchSlot{lineNumber: lineNumber, readErr: err}
			return
		}
		outcome := make(chan batchOutcome, 1)
		ordered <- batchSlot{lineNumber: lineNumber, outcome: outcome}
		if oversized {
			envelope, diagnostic := errorEnvelope(Request{}, inputError("ROW_TOO_LARGE", "", "batch row exceeds %d bytes", maxRequestBytes))
			outcome <- batchOutcome{envelope, diagnostic}
			continue
		}
		// The reader reuses its buffer for the next line.
		job := batchJob{row: bytes.Clone(row), outcome: outcome}
		select {
		case <-stop:
			return
		case jobs <- job:
		}
	}
}

func emitBatch(ordered <-chan batchSlot, inFlight <-chan struct{}, stdout, stderr io.Writer) int {
	status := 0
	for slot := range ordered {
		if slot.readErr != nil {
			return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "read batch line %d: %v", slot.lineNumber, slot.readErr))
		}
		result := <-slot.outcome
		result.envelope.LineNumber = slot.lineNumber
		rowStatus := writeResponse(stdout, stderr, result.envelope, result.diagnostic)
		if rowStatus == 2 {
			return rowStatus
		}
		<-inFlight
		status = max(status, rowStatus)
	}
	return status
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
