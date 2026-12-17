package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dataplane"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/wsmanager"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// runDataNode serves only the relay endpoints against the local SQLite
// replica and the control-plane quota ledger. No management route, background
// control task, local wallet write, or password login exists in this process.
func runDataNode(startTime time.Time) {
	defer func() {
		if err := model.CloseDB(); err != nil {
			common.SysError(common.LogText("failed to close data node replica database: %v", err))
		}
	}()
	common.SysLog(common.LogText("API Gateway %s started", common.Version))
	jsplugin.DefaultRegistry.RestrictToStaticAPIKeyProviders()
	if os.Getenv("GIN_MODE") != "debug" {
		gin.SetMode(gin.ReleaseMode)
	}
	nodeRuntime, err := dataplane.StartNodeFromEnv(model.ApplyDataNodeSnapshot)
	if err != nil {
		common.FatalLog(common.LogText("failed to start data node runtime: %s", err.Error()))
		return
	}
	if nodeRuntime == nil {
		common.FatalLog(common.LogText("NODE_ROLE=data requires DATA_NODE_CONTROL_URL"))
		return
	}
	defer func() {
		if err := nodeRuntime.Close(); err != nil {
			common.SysError(common.LogText("failed to close data node runtime: %v", err))
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	initialCtx, initialCancel := context.WithTimeout(ctx, 30*time.Second)
	_, err = nodeRuntime.InitialSync(initialCtx)
	initialCancel()
	if err != nil {
		common.FatalLog(common.LogText("failed to load data node snapshot: %s", err.Error()))
		return
	}
	if !nodeRuntime.SnapshotFresh() {
		common.FatalLog(common.LogText("data node snapshot is not fresh after the initial sync"))
		return
	}
	service.EnableRemoteBilling(nodeRuntime.Runtime.Ledger, nodeRuntime.PriceVersion)
	service.SetRemoteSnapshotStaleNotifier(nodeRuntime.RequestSnapshotRefresh)
	service.SetRemoteBillingSummary(nodeRuntime.BillingSummary)
	service.SetRemoteErrorLogSink(nodeRuntime.EnqueueErrorLog)
	defer service.DisableRemoteBilling()
	common.DataNodeReady = nodeRuntime.SnapshotFresh
	nodeRuntime.Start(ctx)

	server := gin.New()
	if err := middleware.ConfigureTrustedProxies(server); err != nil {
		common.FatalLog(common.LogText("failed to configure trusted proxies: %s", err.Error()))
		return
	}
	server.Use(middleware.PanicRecover())
	server.Use(middleware.RequestId())
	server.Use(middleware.SecurityHeaders())
	server.Use(middleware.I18n())
	middleware.SetUpLogger(server)
	router.SetDataNodeRouter(server)

	host := os.Getenv("HOST")
	port := os.Getenv("PORT")
	if port == "" {
		port = strconv.Itoa(*common.Port)
	}
	srv := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           server,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			common.FatalLog(common.LogText("failed to start HTTP server: %s", err.Error()))
		}
	}()
	time.Sleep(100 * time.Millisecond)
	common.LogStartupSuccess(startTime, host, port)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit
	common.SysLog(common.LogText("received signal: %v, shutting down...", sig))
	common.DataNodeReady = func() bool { return false }
	shutdownTimeout := time.Duration(common.GetEnvOrDefault("SHUTDOWN_TIMEOUT_SECONDS", 120)) * time.Second
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	var drainWG sync.WaitGroup
	drainWG.Go(func() {
		if err := srv.Shutdown(shutdownCtx); err != nil {
			common.SysError(common.LogText("server forced to shutdown: %v", err))
		}
	})
	drainWG.Go(func() {
		if _, err := wsmanager.CloseAllAndWait(shutdownCtx, "server shutting down"); err != nil {
			common.SysError(common.LogText("active websockets forced to shutdown: %v", err))
		}
	})
	drainWG.Wait()
	cancel()
	nodeRuntime.Wait()
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 15*time.Second)
	if _, err := nodeRuntime.Drain(flushCtx); err != nil {
		common.SysError(common.LogText("data node final outbox drain failed: %v", err))
	}
	flushCancel()
	common.DataNodeReady = nil
}

// prepareDataNodeSQLite creates the local replica file with owner-only access
// before SQLite opens it, including any journals left by a previous crash.
func prepareDataNodeSQLite() error {
	path := os.Getenv("SQLITE_PATH")
	if strings.TrimSpace(path) == "" || path != strings.TrimSpace(path) ||
		strings.HasPrefix(strings.ToLower(path), "file:") || strings.ContainsAny(path, "?#\x00") {
		return errors.New("SQLITE_PATH must be a plain filesystem path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
