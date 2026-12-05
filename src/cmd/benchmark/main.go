// Command benchmark generates datasets and profiles the same entry point as bond-engine.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"

	"github.com/Mayur589/pricing-engine/src/internal/benchdata"
	"github.com/Mayur589/pricing-engine/src/internal/cli"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: benchmark <generate|profile> [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "generate":
		err = generate(os.Args[2:])
	case "profile":
		err = profile(os.Args[2:])
	default:
		err = fmt.Errorf("unknown benchmark command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(args []string) error {
	flags := flag.NewFlagSet("generate", flag.ContinueOnError)
	dir := flags.String("output", "", "workload directory")
	rows := flags.Int("rows", 100_000, "number of requests per scenario")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *rows < 1 || flags.NArg() != 0 {
		return errors.New("generate requires -output and a positive row count")
	}
	calendars, terms, market := benchdata.Datasets()
	for _, input := range []struct {
		name string
		data []byte
	}{{"calendars.json", calendars}, {"terms.json", terms}, {"market.json", market}} {
		if err := os.WriteFile(filepath.Join(*dir, input.name), input.data, 0644); err != nil {
			return err
		}
	}
	if err := writeRequests(filepath.Join(*dir, "zero.jsonl"), *rows, false); err != nil {
		return err
	}
	return writeRequests(filepath.Join(*dir, "nonzero.jsonl"), *rows, true)
}

func writeRequests(path string, rows int, nonzero bool) (err error) {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	writer := bufio.NewWriter(file)
	for i := range rows {
		if _, err := writer.Write(benchdata.Request(i, nonzero)); err != nil {
			return err
		}
		if err := writer.WriteByte('\n'); err != nil {
			return err
		}
	}
	return writer.Flush()
}

func profile(args []string) error {
	flags := flag.NewFlagSet("profile", flag.ContinueOnError)
	dir := flags.String("output", "", "profile directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" || flags.NArg() == 0 {
		return errors.New("profile requires -output and CLI arguments after --")
	}
	cpu, err := os.Create(filepath.Join(*dir, "cli.cpu.pprof"))
	if err != nil {
		return err
	}
	if err := pprof.StartCPUProfile(cpu); err != nil {
		return errors.Join(err, cpu.Close())
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	code := cli.Main(flags.Args(), os.Stdout, os.Stderr)
	runtime.ReadMemStats(&after)
	pprof.StopCPUProfile()
	if err := cpu.Close(); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("profiled CLI exited with status %d", code)
	}
	heap, err := os.Create(filepath.Join(*dir, "cli.heap.pprof"))
	if err != nil {
		return err
	}
	runtime.GC()
	if err := errors.Join(pprof.WriteHeapProfile(heap), heap.Close()); err != nil {
		return err
	}
	stats, err := json.Marshal(struct {
		AllocationBytes uint64 `json:"allocationBytes"`
		Allocations     uint64 `json:"allocations"`
	}{after.TotalAlloc - before.TotalAlloc, after.Mallocs - before.Mallocs})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(*dir, "cli.allocations.json"), append(stats, '\n'), 0644)
}
