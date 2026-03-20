// ldap-stub: high-performance LDAP stub server (zero external deps)
// Always returns success for any LDAP operation.
// Search returns 0 entries + SearchResultDone(success).
package main

import (
	"encoding/binary"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"runtime"
	"syscall"
)

const (
	appBindRequest      = 0
	appBindResponse     = 1
	appUnbindRequest    = 2
	appSearchResultDone = 5
	appModifyRequest    = 6
	appModifyResponse   = 7
	appAddRequest       = 8
	appAddResponse      = 9
	appDeleteRequest    = 10
	appDeleteResponse   = 11
	appModifyDNRequest  = 12
	appModifyDNResponse = 13
	appCompareRequest   = 14
	appCompareResponse  = 15
	appAbandonRequest   = 16
	appExtendedRequest  = 23
	appExtendedResponse = 24
)

var (
	addr    = flag.String("addr", ":389", "Listen address")
	logReqs = flag.Bool("log", false, "Log every request (reduces throughput)")
)

func main() {
	flag.Parse()
	runtime.GOMAXPROCS(runtime.NumCPU())

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen %s: %v", *addr, err)
	}
	log.Printf("ldap-stub listening on %s  GOMAXPROCS=%d  logging=%v",
		*addr, runtime.NumCPU(), *logReqs)

	go acceptLoop(ln)

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch
	ln.Close()
}

func acceptLoop(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go handle(c)
	}
}

func handle(c net.Conn) {
	defer c.Close()
	buf := make([]byte, 65536)

	for {
		// Expect SEQUENCE tag 0x30
		if _, err := readFull(c, buf[:1]); err != nil {
			return
		}
		if buf[0] != 0x30 {
			return
		}

		// BER length
		contentLen, err := readBERLen(c, buf)
		if err != nil {
			return
		}
		if contentLen > len(buf) {
			buf = make([]byte, contentLen+16)
		}
		if _, err := readFull(c, buf[:contentLen]); err != nil {
			return
		}
		body := buf[:contentLen]

		// messageID  ::= INTEGER
		msgIDVal, msgIDConsumed, ok := parseTLVValue(body)
		if !ok {
			return
		}

		// protocolOp tag byte
		if msgIDConsumed >= len(body) {
			return
		}
		opTagByte := body[msgIDConsumed]
		opTag := int(opTagByte & 0x1f) // lower 5 bits = application tag number

		if *logReqs {
			log.Printf("peer=%s msgID=%d op=%d", c.RemoteAddr(), decodeInt(msgIDVal), opTag)
		}

		var resp []byte
		switch opTag {
		case appUnbindRequest, appAbandonRequest:
			continue

		case appBindRequest:
			resp = buildResult(msgIDVal, appBindResponse, 0)

		case 3: // SearchRequest → SearchResultDone (no entries)
			resp = buildResult(msgIDVal, appSearchResultDone, 0)

		case appModifyRequest:
			resp = buildResult(msgIDVal, appModifyResponse, 0)

		case appAddRequest:
			resp = buildResult(msgIDVal, appAddResponse, 0)

		case appDeleteRequest:
			resp = buildResult(msgIDVal, appDeleteResponse, 0)

		case appModifyDNRequest:
			resp = buildResult(msgIDVal, appModifyDNResponse, 0)

		case appCompareRequest:
			resp = buildResult(msgIDVal, appCompareResponse, 6) // compareTrue

		case appExtendedRequest:
			resp = buildResult(msgIDVal, appExtendedResponse, 0)

		default:
			resp = buildResult(msgIDVal, opTag+1, 0)
		}

		if len(resp) > 0 {
			if _, err := c.Write(resp); err != nil {
				return
			}
		}
	}
}

// buildResult encodes LDAPMessage with minimal LDAPResult body.
func buildResult(msgIDVal []byte, appCode, resultCode int) []byte {
	// protocolOp body: ENUMERATED(resultCode) + 2x OCTET STRING("")
	opBody := appendTLV(nil, 0x0a, encodeUint(resultCode)) // ENUMERATED
	opBody = appendTLV(opBody, 0x04, nil)                   // matchedDN
	opBody = appendTLV(opBody, 0x04, nil)                   // diagnosticMessage

	// protocolOp: Application | Constructed | appCode
	opTag := byte(0x60 | byte(appCode&0x1f))
	op := append([]byte{opTag}, berLenBytes(len(opBody))...)
	op = append(op, opBody...)

	// messageID field
	msgField := appendTLV(nil, 0x02, msgIDVal)

	// LDAPMessage SEQUENCE
	seqBody := append(msgField, op...)
	pkt := append([]byte{0x30}, berLenBytes(len(seqBody))...)
	pkt = append(pkt, seqBody...)
	return pkt
}

// ---------- BER helpers ----------

func readFull(c net.Conn, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		r, err := c.Read(buf[n:])
		n += r
		if err != nil {
			if n == len(buf) {
				return n, nil
			}
			return n, err
		}
	}
	return n, nil
}

func readBERLen(c net.Conn, tmp []byte) (int, error) {
	if _, err := readFull(c, tmp[:1]); err != nil {
		return 0, err
	}
	b := tmp[0]
	if b < 0x80 {
		return int(b), nil
	}
	n := int(b & 0x7f)
	if n > 4 || n == 0 {
		return 0, nil
	}
	if _, err := readFull(c, tmp[:n]); err != nil {
		return 0, err
	}
	var l int
	for i := 0; i < n; i++ {
		l = (l << 8) | int(tmp[i])
	}
	return l, nil
}

// parseTLVValue parses one TLV, returns (value bytes, total bytes consumed, ok).
func parseTLVValue(data []byte) ([]byte, int, bool) {
	if len(data) < 2 {
		return nil, 0, false
	}
	off := 1
	b := data[off]
	off++
	var length int
	if b < 0x80 {
		length = int(b)
	} else {
		n := int(b & 0x7f)
		if n > 4 || off+n > len(data) {
			return nil, 0, false
		}
		for i := 0; i < n; i++ {
			length = (length << 8) | int(data[off])
			off++
		}
	}
	if off+length > len(data) {
		return nil, 0, false
	}
	return data[off : off+length], off + length, true
}

func appendTLV(dst []byte, tag byte, val []byte) []byte {
	dst = append(dst, tag)
	dst = append(dst, berLenBytes(len(val))...)
	return append(dst, val...)
}

func berLenBytes(n int) []byte {
	switch {
	case n < 0x80:
		return []byte{byte(n)}
	case n < 0x100:
		return []byte{0x81, byte(n)}
	default:
		b := make([]byte, 3)
		b[0] = 0x82
		binary.BigEndian.PutUint16(b[1:], uint16(n))
		return b
	}
}

func encodeUint(v int) []byte {
	switch {
	case v == 0:
		return []byte{0x00}
	case v < 0x80:
		return []byte{byte(v)}
	case v < 0x8000:
		return []byte{byte(v >> 8), byte(v)}
	default:
		return []byte{byte(v >> 16), byte(v >> 8), byte(v)}
	}
}

func decodeInt(b []byte) int64 {
	var v int64
	for _, x := range b {
		v = (v << 8) | int64(x)
	}
	return v
}
