package main

import (
	"bufio"
	"os"
	"regexp"
	"strconv"
)

var benchLine = regexp.MustCompile(`^(Benchmark\S+?)(?:-\d+)?\s+\d+\s+([\d.]+) ns/op`)

// readBench returns ns/op for every benchmark in a go test -bench log.
func readBench(path string) (map[string]float64, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	res := map[string]float64{}
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		if m := benchLine.FindStringSubmatch(sc.Text()); m != nil {
			v, err := strconv.ParseFloat(m[2], 64)
			if err == nil {
				res[m[1]] = v
			}
		}
	}
	return res, sc.Err()
}
