// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package db owns PostgreSQL/GORM lifecycle for proxy processes.
package db

import (
	"context"
	"fmt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"net/url"
	"os"
	"strings"
)

type Context interface {
	Connect() error
	ConnectContext(context.Context) error
	Client() *gorm.DB
	AutoMigrate(...any) error
	Disconnect() error
}
type contextDB struct {
	dsn string
	db  *gorm.DB
}

func NewContext(host, port, name, user, pass string, ssl bool) Context {
	u := url.URL{Scheme: "postgres", User: url.UserPassword(user, pass), Host: host + ":" + port, Path: "/" + name}
	q := u.Query()
	if !ssl {
		q.Set("sslmode", "disable")
	}
	u.RawQuery = q.Encode()
	return &contextDB{dsn: u.String()}
}
func NewContextFromEnv() (Context, error) {
	host := strings.TrimSpace(os.Getenv("DB_HOST"))
	if host == "" {
		return nil, fmt.Errorf("db: DB_HOST must be set")
	}
	port := env("DB_PORT", "5432")
	user := env("DB_USERNAME", "postgres")
	name := env("DB_NAME", "ioc_enforcement_proxy")
	return NewContext(host, port, name, user, os.Getenv("DB_PASSWORD"), false), nil
}
func env(k, d string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return d
}
func (c *contextDB) Connect() error {
	return c.ConnectContext(context.Background())
}
func (c *contextDB) ConnectContext(ctx context.Context) error {
	db, err := gorm.Open(postgres.Open(c.dsn), &gorm.Config{PrepareStmt: true, SkipDefaultTransaction: true, DisableAutomaticPing: true})
	if err != nil {
		return fmt.Errorf("db: connect: %w", err)
	}
	pool, err := db.DB()
	if err != nil {
		return fmt.Errorf("db: connection pool: %w", err)
	}
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return fmt.Errorf("db: connect: %w", err)
	}
	c.db = db
	return nil
}
func (c *contextDB) Client() *gorm.DB {
	if c.db == nil {
		panic("db: client is not initialized — call Connect first")
	}
	return c.db
}
func (c *contextDB) AutoMigrate(dst ...any) error { return c.Client().AutoMigrate(dst...) }
func (c *contextDB) Disconnect() error {
	if c.db == nil {
		return nil
	}
	sqlDB, err := c.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
