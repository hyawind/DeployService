package main

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strconv"
	"time"

	mysql "github.com/go-sql-driver/mysql"
)

const dependencyTableName = "sys_app_dependency"

func checkDependencyDatabase(ctx context.Context, config DependencyMySQLConfig) error {
	database, err := openDependencyDatabase(config)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := database.PingContext(ctx); err != nil {
		return fmt.Errorf("连接依赖数据库失败: %w", err)
	}
	rows, err := database.QueryContext(ctx, "SELECT 1 FROM "+dependencyTableName+" LIMIT 1")
	if err != nil {
		return fmt.Errorf("检查依赖表失败: %w", err)
	}
	rows.Close()
	return nil
}

func replaceDependencySnapshot(ctx context.Context, config DependencyMySQLConfig, appName string, dependencies []AppDependency) error {
	database, err := openDependencyDatabase(config)
	if err != nil {
		return err
	}
	defer database.Close()

	transaction, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开始依赖快照事务失败: %w", err)
	}
	defer transaction.Rollback()

	if _, err := transaction.ExecContext(ctx, "DELETE FROM "+dependencyTableName+" WHERE app_name = ?", appName); err != nil {
		return fmt.Errorf("删除应用旧依赖快照失败: %w", err)
	}
	statement, err := transaction.PrepareContext(ctx,
		"INSERT INTO "+dependencyTableName+" (dependency_type, dependency_name, dependency_version, app_name) VALUES (?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("准备依赖插入语句失败: %w", err)
	}
	defer statement.Close()

	for _, dependency := range dependencies {
		var version any
		if dependency.Version != nil {
			version = *dependency.Version
		}
		if _, err := statement.ExecContext(ctx, dependency.Type, dependency.Name, version, appName); err != nil {
			return fmt.Errorf("写入依赖 %s 失败: %w", dependency.Name, err)
		}
	}
	if err := transaction.Commit(); err != nil {
		return fmt.Errorf("提交依赖快照事务失败: %w", err)
	}
	return nil
}

func openDependencyDatabase(config DependencyMySQLConfig) (*sql.DB, error) {
	if config.Host == "" || config.Database == "" || config.Username == "" {
		return nil, fmt.Errorf("config.json 中依赖数据库配置不完整")
	}
	port := config.Port
	if port == 0 {
		port = 3306
	}
	connectTimeout := durationOrDefault(config.ConnectTimeoutSeconds, 5)
	readTimeout := durationOrDefault(config.ReadTimeoutSeconds, 10)
	writeTimeout := durationOrDefault(config.WriteTimeoutSeconds, 10)
	mysqlConfig := mysql.Config{
		User:                 config.Username,
		Passwd:               config.Password,
		Net:                  "tcp",
		Addr:                 net.JoinHostPort(config.Host, strconv.Itoa(port)),
		DBName:               config.Database,
		ParseTime:            true,
		AllowNativePasswords: true,
		Timeout:              connectTimeout,
		ReadTimeout:          readTimeout,
		WriteTimeout:         writeTimeout,
		Params: map[string]string{
			"charset": "utf8mb4",
		},
	}
	database, err := sql.Open("mysql", mysqlConfig.FormatDSN())
	if err != nil {
		return nil, fmt.Errorf("初始化依赖数据库失败: %w", err)
	}
	maxOpen := config.MaxOpenConnections
	if maxOpen <= 0 {
		maxOpen = 5
	}
	maxIdle := config.MaxIdleConnections
	if maxIdle < 0 {
		maxIdle = 0
	} else if maxIdle == 0 {
		maxIdle = 2
	}
	database.SetMaxOpenConns(maxOpen)
	database.SetMaxIdleConns(maxIdle)
	database.SetConnMaxLifetime(5 * time.Minute)
	return database, nil
}

func durationOrDefault(seconds, defaultSeconds int) time.Duration {
	if seconds <= 0 {
		seconds = defaultSeconds
	}
	return time.Duration(seconds) * time.Second
}
