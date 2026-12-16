package retry

import (
	"errors"
	"net"
	"syscall"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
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

func IsTransientPostgresError(err error) bool {
	return IsPostgresTransactionConflict(err) || IsPostgresConnectionError(err)
}

func IsPostgresConnectionError(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgerrcode.IsConnectionException(pgErr.Code)
	}
	return IsTransientDialError(err)
}

func IsPostgresTransactionConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) &&
		(pgErr.Code == pgerrcode.SerializationFailure || pgErr.Code == pgerrcode.DeadlockDetected)
}
