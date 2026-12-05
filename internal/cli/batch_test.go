package cli

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
)

func TestCLIBatchContinuesAfterBadRows(t *testing.T) {
	good := compactFixtureRequest(t, "demand-arc.json")
	for _, tc := range []struct {
		name, row, code string
	}{
		{"malformed JSON", `{"schemaVersion":`, "INVALID_JSON"},
		{"blank line", "", "INVALID_JSON"},
		{"oversized row", strings.Repeat("x", 2*maxRequestBytes), "ROW_TOO_LARGE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeCLIFile(t, "input.jsonl", []byte(good+"\r\n"+tc.row+"\n"+good))
			var stdout, stderr bytes.Buffer
			code := Main([]string{"batch", "--input", path, "--workers", "1"}, &stdout, &stderr)
			if code != 1 || stderr.Len() != 0 {
				t.Fatalf("batch returned %d, stderr = %q", code, stderr.String())
			}
			rows := readBatchResponses(t, stdout.Bytes())
			if len(rows) != 3 || rows[0].Status != "OK" || rows[1].Status != "ERROR" || rows[2].Status != "OK" || rows[1].Error == nil || rows[1].Error.Code != tc.code {
				t.Fatalf("batch output = %s, want OK, %s, OK", stdout.String(), tc.code)
			}
			if rows[0].RequestID == nil || rows[2].RequestID == nil || *rows[0].RequestID != *rows[2].RequestID {
				t.Fatal("batch did not preserve repeated request IDs")
			}
		})
	}
}

func TestCLIBatchRowSizeBoundary(t *testing.T) {
	good := compactFixtureRequest(t, "demand-arc.json")
	exact := good + strings.Repeat(" ", maxRequestBytes-len(good))
	path := writeCLIFile(t, "boundary.jsonl", []byte(exact+"\r\n"+exact+" \r\n"+exact))
	var stdout, stderr bytes.Buffer
	code := Main([]string{"batch", "--input", path}, &stdout, &stderr)
	rows := readBatchResponses(t, stdout.Bytes())
	if code != 1 || stderr.Len() != 0 || len(rows) != 3 || rows[0].Status != "OK" || rows[2].Status != "OK" || rows[1].Error == nil || rows[1].Error.Code != "ROW_TOO_LARGE" {
		t.Errorf("boundary batch returned %d, stdout = %s, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestCLIBatchMatchesSingleResponse(t *testing.T) {
	request := fixtureDirectory + "demand-arc.json"
	batch := writeCLIFile(t, "input.jsonl", []byte(compactFixtureRequest(t, "demand-arc.json")+"\n"))
	var single, stdout, stderr bytes.Buffer
	if Main([]string{"run", "--request", request}, &single, &stderr) != 0 || Main([]string{"batch", "--input", batch}, &stdout, &stderr) != 0 || stderr.Len() != 0 {
		t.Fatalf("single = %q, batch = %q, stderr = %q", single.String(), stdout.String(), stderr.String())
	}
	batchOnlyField := []byte(`"lineNumber":1,`)
	if !bytes.Contains(stdout.Bytes(), batchOnlyField) || !bytes.Equal(bytes.Replace(stdout.Bytes(), batchOnlyField, nil, 1), single.Bytes()) {
		t.Errorf("batch response differs from single run: %s vs %s", stdout.String(), single.String())
	}
}

func TestCLIBatchUsageAndIOFailures(t *testing.T) {
	for _, args := range [][]string{
		{"batch"},
		{"batch", "--input", "unused", "--workers", "0"},
		{"batch", "--input", "unused", "--workers", "33"},
		{"batch", "--input", t.TempDir() + "/missing.jsonl"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Main(args, &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("batch returned %d, stdout = %q, stderr = %q for %v", code, stdout.String(), stderr.String(), args)
		}
	}
	var stdout, stderr bytes.Buffer
	line := compactFixtureRequest(t, "demand-arc.json") + "\n"
	stream := io.MultiReader(strings.NewReader(line), failingBatchReader{})
	code := runBatch(io.NopCloser(stream), 4, dispatcher{}.dispatch, &stdout, &stderr)
	rows := readBatchResponses(t, stdout.Bytes())
	if code != 2 || len(rows) != 1 || rows[0].Status != "OK" || !strings.Contains(stderr.String(), "read batch line 2") {
		t.Errorf("I/O failure returned %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestCLIBatchWorkerCountsProduceIdenticalOutput(t *testing.T) {
	curve := compactFixtureRequest(t, "curve-price.json")
	solve := compactFixtureRequest(t, "solve-yield.json")
	demand := compactFixtureRequest(t, "demand-model.json")
	batch := strings.Join([]string{solve, `{"broken":`, curve, strings.Repeat("x", maxRequestBytes+1), demand, "", curve}, "\n")
	input := writeCLIFile(t, "mixed.jsonl", []byte(batch))
	args := []string{"batch", "--input", input, "--calendars", fixtureDirectory + "calendars.json",
		"--terms", fixtureDirectory + "terms.json", "--market", fixtureDirectory + "market.json"}
	var serial []byte
	for _, workers := range []string{"1", "4", "8"} {
		t.Run(workers, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Main(append(args, "--workers", workers), &stdout, &stderr)
			rows := readBatchResponses(t, stdout.Bytes())
			if code != 1 || stderr.Len() != 0 || len(rows) != 7 || rows[0].Status != "OK" || rows[6].Status != "OK" || rows[3].Status != "ERROR" {
				t.Fatalf("batch returned %d with stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
			}
			if workers == "1" {
				serial = bytes.Clone(stdout.Bytes())
			} else if !bytes.Equal(serial, stdout.Bytes()) {
				t.Errorf("stdout for %s workers differs from one worker", workers)
			}
		})
	}
}

func TestBatchSlowFirstRowBoundsPendingWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const workers = 4
		limit := batchWindow(workers)
		total := limit * 2
		var input strings.Builder
		for i := 1; i <= total; i++ {
			input.WriteString(strconv.Itoa(i) + "\n")
		}
		releaseFirst := make(chan struct{})
		started := make(chan string, total)
		finished := make(chan string, total)
		dispatch := func(row []byte) (responseEnvelope, error) {
			id := string(row)
			started <- id
			if id == "1" {
				<-releaseFirst
			}
			finished <- id
			return successEnvelope(Request{ID: id, Operation: ScheduleOperation}, nil, id), nil
		}
		var stdout, stderr bytes.Buffer
		status := make(chan int, 1)
		go func() {
			status <- runBatch(io.NopCloser(strings.NewReader(input.String())), workers, dispatch, &stdout, &stderr)
		}()
		synctest.Wait()
		if len(started) != limit || len(finished) != limit-1 || stdout.Len() != 0 {
			t.Errorf("while first row was blocked: started %d, finished %d, wrote %d bytes; want %d, %d, 0", len(started), len(finished), stdout.Len(), limit, limit-1)
		}
		close(releaseFirst)
		if code := <-status; code != 0 || stderr.Len() != 0 {
			t.Fatalf("batch returned %d, stderr = %q", code, stderr.String())
		}
		rows := readBatchResponses(t, stdout.Bytes())
		if len(rows) != total {
			t.Fatalf("got %d responses, want %d", len(rows), total)
		}
		for i, row := range rows {
			if row.RequestID == nil || *row.RequestID != strconv.Itoa(i+1) {
				t.Errorf("response %d contains out-of-order request ID %v", i+1, row.RequestID)
			}
		}
	})
}

func TestBatchWriteFailureInterruptsInput(t *testing.T) {
	row := compactFixtureRequest(t, "demand-arc.json") + "\n"
	synctest.Test(t, func(t *testing.T) {
		input := &blockingBatchInput{first: strings.NewReader(row), reading: make(chan struct{}), closed: make(chan struct{})}
		stdout := batchWriter(func([]byte) (int, error) {
			<-input.reading
			return 0, errors.New("write failure")
		})
		var stderr bytes.Buffer
		code := runBatch(input, 4, dispatcher{}.dispatch, stdout, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "write response: write failure") {
			t.Errorf("write failure returned %d, stderr = %q", code, stderr.String())
		}
	})
}

type blockingBatchInput struct {
	first   *strings.Reader
	reading chan struct{}
	closed  chan struct{}
}

func (input *blockingBatchInput) Read(buffer []byte) (int, error) {
	if input.first.Len() > 0 {
		return input.first.Read(buffer)
	}
	close(input.reading)
	<-input.closed
	return 0, io.ErrClosedPipe
}

func (input *blockingBatchInput) Close() error {
	close(input.closed)
	return nil
}

type batchWriter func([]byte) (int, error)

func (writer batchWriter) Write(data []byte) (int, error) { return writer(data) }

type failingBatchReader struct{}

func (failingBatchReader) Read([]byte) (int, error) { return 0, errors.New("read failure") }

func compactFixtureRequest(t *testing.T, filename string) string {
	t.Helper()
	var request map[string]any
	if err := json.Unmarshal(fixture(t, filename), &request); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(request, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readBatchResponses(t *testing.T, output []byte) []responseEnvelope {
	t.Helper()
	if len(output) == 0 || output[len(output)-1] != '\n' {
		t.Fatalf("expected newline-terminated batch output, got %q", output)
	}
	lines := bytes.Split(output[:len(output)-1], []byte{'\n'})
	rows := make([]responseEnvelope, len(lines))
	for i, line := range lines {
		if err := json.Unmarshal(line, &rows[i]); err != nil {
			t.Fatalf("invalid response at row %d: %v", i+1, err)
		}
		if rows[i].LineNumber != i+1 {
			t.Errorf("row %d has lineNumber %d", i+1, rows[i].LineNumber)
		}
	}
	return rows
}
