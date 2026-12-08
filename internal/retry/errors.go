package retry

import (
	"errors"
	"net"
	"strings"
	"syscall"
)

func IsTransientDialError(err error) bool {
	var op *net.OpError
	if errors.As(err, &op) && op.Op != "dial" && op.Op != "proxyconnect" {
		return false
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return dns.IsTimeout || dns.IsTemporary
	}
	if op == nil {
		return false
	}
	var errno syscall.Errno
	if errors.As(op, &errno) {
		switch errno {
		case syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.ENETDOWN, syscall.EHOSTDOWN:
			return true
		case syscall.ENOENT:
			return op.Net == "unix"
		}
	}
	return op.Timeout()
}

func IsPostgresConnectionError(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return strings.HasPrefix(pgErr.SQLState(), "08")
	}
	return IsTransientDialError(err)
}
