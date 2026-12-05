package cli

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/Mayur589/pricing-engine/src/internal/boundedcache"
)

const maxRequestBytes = 1 << 20

type dataPaths struct {
	terms, calendars, market string
}

var errFileTooLarge = errors.New("file exceeds the size limit")

// Main executes a bond-engine subcommand and returns its process exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	const usage = "usage: bond-engine <validate|run|batch> [flags]"
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	if len(args) == 0 || (args[0] != "validate" && args[0] != "run" && args[0] != "batch") {
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "%s", usage))
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var paths dataPaths
	flags.StringVar(&paths.calendars, "calendars", "", "calendar data (up to 16 MiB)")
	flags.StringVar(&paths.terms, "terms", "", "bond terms (up to 16 MiB, requires --calendars)")
	flags.StringVar(&paths.market, "market", "", "market data (up to 16 MiB)")
	var requestPath, batchPath string
	var workers int
	switch command {
	case "run":
		flags.StringVar(&requestPath, "request", "", "request JSON (up to 1 MiB)")
	case "batch":
		flags.StringVar(&batchPath, "input", "", "JSONL requests (up to 1 MiB per row)")
		flags.IntVar(&workers, "workers", 1, "number of batch workers (1–32)")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stdout)
			fmt.Fprintf(stdout, "usage: bond-engine %s [flags]\n", command)
			flags.PrintDefaults()
			return 0
		}
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "%v", err))
	}
	if flags.NArg() > 0 {
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "unexpected argument %q", flags.Arg(0)))
	}
	if command == "run" && requestPath == "" {
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "--request is required"))
	}
	if command == "batch" && batchPath == "" {
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "batch requires --input"))
	}
	if command == "batch" && (workers < 1 || workers > 32) {
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "--workers must be between 1 and 32"))
	}
	if command == "validate" && paths == (dataPaths{}) {
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "supply at least one dataset to validate"))
	}

	engine, err := loadDatasets(paths)
	if err != nil {
		return writeStartupError(stderr, err)
	}
	switch command {
	case "validate":
		return 0
	case "batch":
		file, err := os.Open(batchPath)
		if err != nil {
			return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "open batch input: %v", err))
		}
		engine.flows = boundedcache.New[settlementFlowKey, bond.CashFlowResult](preparedFlowLimit)
		return runBatch(file, workers, engine.dispatch, stdout, stderr)
	}
	data, err := readLimitedFile(requestPath, maxRequestBytes)
	if errors.Is(err, errFileTooLarge) {
		envelope, diagnostic := errorEnvelope(Request{}, inputError("ROW_TOO_LARGE", "", "request exceeds %d bytes", maxRequestBytes))
		return writeResponse(stdout, stderr, envelope, diagnostic)
	}
	if err != nil {
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "read request: %v", err))
	}
	envelope, diagnostic := engine.dispatch(data)
	return writeResponse(stdout, stderr, envelope, diagnostic)
}

func loadDatasets(paths dataPaths) (dispatcher, error) {
	engine := dispatcher{digests: make(map[string]datasetDigest)}
	if paths.terms != "" && paths.calendars == "" {
		return dispatcher{}, inputError("INVALID_REQUEST", "", "--terms requires --calendars")
	}
	var calendars CalendarSet
	if paths.calendars != "" {
		data, err := readLimitedFile(paths.calendars, MaxDatasetBytes)
		if err != nil {
			return dispatcher{}, inputError("INVALID_CALENDAR", "", "read calendar file: %v", err)
		}
		calendars, err = DecodeCalendars(data)
		if err != nil {
			return dispatcher{}, err
		}
		engine.digests["calendars"] = digest(calendars.ID, data)
	}
	if paths.terms != "" {
		data, err := readLimitedFile(paths.terms, MaxDatasetBytes)
		if err != nil {
			return dispatcher{}, inputError("INVALID_TERMS", "", "read term file: %v", err)
		}
		engine.terms, err = DecodeTerms(data, calendars)
		if err != nil {
			return dispatcher{}, err
		}
		engine.digests["terms"] = digest(engine.terms.ID, data)
	}
	if paths.market != "" {
		data, err := readLimitedFile(paths.market, MaxDatasetBytes)
		if err != nil {
			return dispatcher{}, inputError("INVALID_MARKET", "", "read market file: %v", err)
		}
		engine.market, err = DecodeMarket(data)
		if err != nil {
			return dispatcher{}, err
		}
		engine.digests["market"] = digest(engine.market.ID(), data)
		if err := engine.validateMarketReferences(); err != nil {
			return dispatcher{}, err
		}
	}
	return engine, nil
}

func (engine dispatcher) validateMarketReferences() error {
	for i, id := range engine.terms.order {
		terms := engine.terms.Bonds[id]
		if terms.FloatingTerms == nil {
			continue
		}
		indexID := terms.FloatingTerms.IndexID
		index, found := engine.market.Index(indexID)
		path := indexPath("/bonds", i) + "/coupon/indexId"
		if !found {
			return inputError("INVALID_TERMS", path, "unknown floating index %q", indexID)
		}
		if index.Currency != terms.Currency {
			return inputError("CURRENCY_MISMATCH", path, "index %q uses %s, bond uses %s", indexID, index.Currency, terms.Currency)
		}
	}
	return nil
}

func digest(id string, data []byte) datasetDigest {
	return datasetDigest{ID: id, SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
}

func readLimitedFile(path string, limit int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%w of %d bytes", errFileTooLarge, limit)
	}
	return data, nil
}

func writeStartupError(stderr io.Writer, cause error) int {
	envelope, diagnostic := errorEnvelope(Request{}, cause)
	if diagnostic != nil {
		fmt.Fprintf(stderr, "bond-engine: %v\n", diagnostic)
	}
	data, err := encodeResponse(envelope)
	if err == nil {
		_, err = stderr.Write(data)
	}
	if err != nil {
		fmt.Fprintf(stderr, "bond-engine: write startup error: %v\n", err)
	}
	return 2
}

func writeResponse(stdout, stderr io.Writer, envelope responseEnvelope, diagnostic error) int {
	data, err := encodeResponse(envelope)
	if err != nil {
		lineNumber := envelope.LineNumber
		request := Request{Operation: envelope.Operation}
		if envelope.RequestID != nil {
			request.ID, request.idPresent = *envelope.RequestID, true
		}
		envelope, diagnostic = errorEnvelope(request, err)
		envelope.LineNumber = lineNumber
		data, err = encodeResponse(envelope)
	}
	if diagnostic != nil {
		fmt.Fprintf(stderr, "bond-engine: %v\n", diagnostic)
	}
	if err == nil {
		var written int
		written, err = stdout.Write(data)
		if err == nil && written != len(data) {
			err = io.ErrShortWrite
		}
	}
	if err != nil {
		return writeStartupError(stderr, inputError("INVALID_REQUEST", "", "write response: %v", err))
	}
	if envelope.Status == "ERROR" {
		return 1
	}
	return 0
}
