package mysql

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"os"
)

// gtidLines are statements of a dump that only the server it came from can apply.
var gtidLines = [][]byte{
	[]byte("SET @@GLOBAL.GTID_PURGED"),
	[]byte("SET @@SESSION.SQL_LOG_BIN"),
}

// FilterDump drops the GTID statements of a dump made on another MySQL 8+/9 server; everything else passes
// unchanged. A GTID_PURGED statement may span several lines (many server ids): it is skipped up to its ";".
// Lines of any length pass (extended INSERTs are megabytes long).
func FilterDump(r io.Reader) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		br := bufio.NewReaderSize(r, 1<<20)
		skipping := false
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				trimmed := bytes.TrimSpace(line)
				switch {
				case skipping:
					skipping = !bytes.HasSuffix(trimmed, []byte(";"))
				case isGTID(trimmed):
					skipping = !bytes.HasSuffix(trimmed, []byte(";"))
				default:
					if _, werr := pw.Write(line); werr != nil {
						return
					}
				}
			}
			if err == io.EOF {
				pw.Close()
				return
			}
			if err != nil {
				pw.CloseWithError(err)
				return
			}
		}
	}()
	return pr
}

func isGTID(line []byte) bool {
	for _, p := range gtidLines {
		if bytes.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

// OpenDump opens a dump file, plain SQL or gzip (recognized by its content, not by the name).
func OpenDump(file string) (io.ReadCloser, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReader(f)
	magic, _ := br.Peek(2)
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			f.Close()
			return nil, err
		}
		return readCloser{Reader: gz, close: func() error { gz.Close(); return f.Close() }}, nil
	}
	return readCloser{Reader: br, close: f.Close}, nil
}

type readCloser struct {
	io.Reader
	close func() error
}

func (r readCloser) Close() error { return r.close() }
