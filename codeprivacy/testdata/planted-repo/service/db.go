package service

// Planted secrets for PC-170's tests. Every value below is fake, and every one must be
// absent from anything that reaches a provider or the sent-code log.

import "database/sql"

const (
	DB_PASSWORD = "plantedDbPassw0rd-41"
	dsn         = "postgres://payments:plantedDsnPassw0rd-77@db.internal:5432/payments?sslmode=require"
)

func Open() (*sql.DB, error) {
	return sql.Open("postgres", dsn)
}

// Pool sizing: the kind of code the analysis is actually about.
func Configure(db *sql.DB) {
	db.SetMaxOpenConns(500)
	db.SetMaxIdleConns(50)
}
