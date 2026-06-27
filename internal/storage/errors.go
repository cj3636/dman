package storage

import (
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/go-sql-driver/mysql"
)

func DescribeError(err error) string {
	if err == nil {
		return ""
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return describeMySQLError(mysqlErr)
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return fmt.Sprintf("network error while talking to storage backend: %v", err)
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "max_allowed_packet") || strings.Contains(lower, "packet bigger"):
		return "MariaDB/MySQL packet size error: a query packet exceeded max_allowed_packet. dman stores MariaDB content in chunks; if this persists, verify the server is running the updated dman build and consider raising max_allowed_packet."
	case strings.Contains(lower, "connection refused"):
		return "MariaDB/MySQL connection refused: check db.addr/db.socket and confirm the database server is running."
	case strings.Contains(lower, "connection reset"):
		return "MariaDB/MySQL connection reset: the database closed the connection during the operation; check MariaDB logs and network/socket health."
	case strings.Contains(lower, "context deadline exceeded"):
		return "MariaDB/MySQL operation timed out: the database did not respond before dman's operation deadline."
	default:
		return msg
	}
}

func describeMySQLError(err *mysql.MySQLError) string {
	switch err.Number {
	case 1044, 1045:
		return fmt.Sprintf("MariaDB/MySQL authentication or permission error (%d): check db.user and db.credential/db.password privileges for the configured database.", err.Number)
	case 1049:
		return "MariaDB/MySQL database not found (1049): create the configured db.db database or update the dman config."
	case 1054:
		return "MariaDB/MySQL schema error (1054): an expected column is missing; restart dman so migrations can run, then retry."
	case 1062:
		return "MariaDB/MySQL duplicate key error (1062): a storage key already exists unexpectedly; retry the operation."
	case 1114:
		return "MariaDB/MySQL table is full (1114): free disk space or increase the database tablespace size."
	case 1142:
		return "MariaDB/MySQL permission error (1142): grant the dman user SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, and INDEX on the configured database."
	case 1146:
		return "MariaDB/MySQL table missing (1146): dman schema was not created; check database privileges and restart dman."
	case 1153:
		return "MariaDB/MySQL packet size error (1153): a packet exceeded max_allowed_packet. dman chunks MariaDB file content in current builds; if this persists, verify the server binary was updated or raise max_allowed_packet."
	case 1205:
		return "MariaDB/MySQL lock wait timeout (1205): another transaction held a lock too long; retry the operation."
	case 1213:
		return "MariaDB/MySQL deadlock (1213): retry the operation; dman will also retry transient deadlocks internally."
	case 1406:
		return "MariaDB/MySQL data too long (1406): a value exceeded a schema column limit, likely a very long user or path."
	case 2002:
		return "MariaDB/MySQL connection error (2002): check db.addr/db.socket and database availability."
	case 2006:
		return "MariaDB/MySQL server has gone away (2006): the database closed the connection, often because of timeout or packet size limits."
	case 2013:
		return "MariaDB/MySQL lost connection (2013): the database connection dropped during the query; check MariaDB logs."
	default:
		return fmt.Sprintf("MariaDB/MySQL error %d: %s", err.Number, err.Message)
	}
}

func retryableStorageError(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1205, 1213, 2006, 2013:
			return true
		default:
			return false
		}
	}
	var netErr net.Error
	return errors.As(err, &netErr) && (netErr.Timeout() || netErr.Temporary())
}
