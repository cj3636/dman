package storage

import (
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestDescribeMySQLPacketError(t *testing.T) {
	msg := DescribeError(&mysql.MySQLError{Number: 1153, Message: "Got a packet bigger than 'max_allowed_packet' bytes"})
	if !strings.Contains(msg, "packet size") || !strings.Contains(msg, "max_allowed_packet") {
		t.Fatalf("unexpected message: %s", msg)
	}
}

func TestDescribeMySQLPermissionError(t *testing.T) {
	msg := DescribeError(&mysql.MySQLError{Number: 1045, Message: "Access denied"})
	if !strings.Contains(msg, "permission") && !strings.Contains(msg, "authentication") {
		t.Fatalf("unexpected message: %s", msg)
	}
}
