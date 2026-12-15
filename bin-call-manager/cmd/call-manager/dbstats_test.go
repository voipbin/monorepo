package main

import (
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus"
)

func Test_registerDBStats(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("could not create sqlmock: %v", err)
	}
	mock.ExpectClose()
	defer func() { _ = db.Close() }()

	const maxOpen = 7
	db.SetMaxOpenConns(maxOpen)

	reg := prometheus.NewRegistry()
	registerDBStats(reg, db)

	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("could not gather: %v", err)
	}

	count := 0
	for _, f := range families {
		name := f.GetName()
		if !strings.HasPrefix(name, "go_sql_") {
			continue
		}
		count++

		for _, m := range f.GetMetric() {
			found := false
			for _, l := range m.GetLabel() {
				if l.GetName() == "db_name" && l.GetValue() == "call-manager" {
					found = true
				}
			}
			if !found {
				t.Errorf("metric %s has no db_name=call-manager label", name)
			}

			if name == "go_sql_max_open_connections" && m.GetGauge().GetValue() != maxOpen {
				t.Errorf("go_sql_max_open_connections. expect: %d, got: %v", maxOpen, m.GetGauge().GetValue())
			}
		}
	}
	if count != 9 {
		t.Errorf("go_sql_ metric families. expect: 9, got: %d", count)
	}
}
