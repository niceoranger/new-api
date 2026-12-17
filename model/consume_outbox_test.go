package model

import (
	"errors"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupConsumeOutbox(t *testing.T, engine common.DatabaseType, separate bool) {
	t.Helper()
	oldDB, oldLogs, oldExport, oldSink := DB, LOG_DB, common.DataExportEnabled, RemoteConsumeLogSink
	t.Cleanup(func() {
		DB, LOG_DB, common.DataExportEnabled, RemoteConsumeLogSink = oldDB, oldLogs, oldExport, oldSink
	})
	common.DataExportEnabled = false
	RemoteConsumeLogSink = nil
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() { common.SetDatabaseTypes(oldMain, oldLog) })
	common.SetDatabaseTypes(engine, engine)
	var dsn string
	var driver gorm.Dialector
	versionQuery := "SELECT version()"
	switch engine {
	case common.DatabaseTypeMySQL:
		dsn = os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		cfg, err := mysqldriver.ParseDSN(dsn)
		require.NoError(t, err)
		cfg.ClientFoundRows = true
		dsn = cfg.FormatDSN()
		driver = mysql.Open(dsn)
	case common.DatabaseTypePostgreSQL:
		dsn = os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		driver = postgres.Open(dsn)
	default:
		driver = sqlite.Open(":memory:")
		versionQuery = "SELECT sqlite_version()"
	}
	DB = commercialMatrixDatabase(t, engine, dsn, driver)
	LOG_DB = DB
	if separate {
		LOG_DB = commercialMatrixDatabase(t, engine, dsn, driver)
	}
	var version string
	require.NoError(t, DB.Raw(versionQuery).Scan(&version).Error)
	t.Logf("%s %s", engine, version)
	for range 2 {
		require.NoError(t, DB.AutoMigrate(&ConsumeLogOutbox{}))
		require.NoError(t, LOG_DB.AutoMigrate(&ConsumeLogReceipt{}))
	}
	require.NoError(t, LOG_DB.AutoMigrate(&Log{}))
}

func TestConsumeOutboxSettlementDatabaseMatrix(t *testing.T) {
	for _, engine := range []common.DatabaseType{common.DatabaseTypeSQLite, common.DatabaseTypeMySQL, common.DatabaseTypePostgreSQL} {
		t.Run(string(engine), func(t *testing.T) {
			setupConsumeOutbox(t, engine, false)
			testConsumeOutboxSettlement(t)
		})
	}
}

func testConsumeOutboxSettlement(t *testing.T) {
	fallback := &Log{Type: LogTypeConsume, Quota: 9, Content: "fallback"}
	rollback := errors.New("settlement aborted")
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := EnqueuePendingConsumeLogTx(tx, "aborted", fallback); err != nil {
			return err
		}
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	start := time.Now().UnixMilli()
	require.NoError(t, EnqueuePendingConsumeLogTx(DB, "event", fallback))
	var pending []ConsumeLogOutbox
	require.NoError(t, DB.Find(&pending).Error)
	require.Len(t, pending, 1)
	assert.GreaterOrEqual(t, pending[0].NextAttempt, start+30_000)
	assert.LessOrEqual(t, pending[0].NextAttempt, time.Now().UnixMilli()+30_000)
	require.NoError(t, EnqueueConsumeLogTx(DB, "event", &Log{Type: LogTypeConsume, Quota: 9, Content: "details"}))
	require.NoError(t, EnqueuePendingConsumeLogTx(DB, "event", fallback))
	require.NoError(t, EnqueueConsumeLogTx(DB, "event", fallback))
	_, err = deliverConsumeLogs(t.Context())
	require.NoError(t, err)
	require.NoError(t, EnqueueConsumeLogTx(DB, "event", fallback))
	require.NoError(t, EnqueuePendingConsumeLogTx(DB, "EVENT", fallback))
	require.NoError(t, DB.Model(&ConsumeLogOutbox{}).Where("pending = ?", true).Update("next_attempt", 0).Error)
	_, err = deliverConsumeLogs(t.Context())
	require.NoError(t, err)
	var logs []Log
	require.NoError(t, LOG_DB.Order("id").Find(&logs).Error)
	require.Len(t, logs, 2)
	assert.Equal(t, "details", logs[0].Content)
	assert.Equal(t, "fallback", logs[1].Content)
	assert.Equal(t, fallback.RequestId, logs[1].RequestId)
}

func TestConsumeOutboxRetryAndRestart(t *testing.T) {
	setupConsumeOutbox(t, common.DatabaseTypeSQLite, true)
	require.NoError(t, EnqueueConsumeLogTx(DB, "retry", &Log{Type: LogTypeConsume, Quota: 42}))
	require.NoError(t, LOG_DB.Migrator().DropTable(&Log{}))
	_, err := deliverConsumeLogs(t.Context())
	require.Error(t, err)
	var receipts int64
	require.NoError(t, LOG_DB.Model(&ConsumeLogReceipt{}).Count(&receipts).Error)
	assert.Zero(t, receipts)
	var row ConsumeLogOutbox
	require.NoError(t, DB.First(&row).Error)
	assert.Equal(t, 1, row.Attempts)
	require.NoError(t, LOG_DB.AutoMigrate(&Log{}))
	require.NoError(t, DB.Model(&row).Update("next_attempt", 0).Error)
	// Simulate a crash after the log commit but before acknowledging the row.
	require.NoError(t, DB.Exec("CREATE TRIGGER fail_ack BEFORE DELETE ON consume_log_outboxes BEGIN SELECT RAISE(ABORT, 'lost ack'); END").Error)
	_, err = deliverConsumeLogs(t.Context())
	require.ErrorContains(t, err, "lost ack")
	require.NoError(t, DB.Exec("DROP TRIGGER fail_ack").Error)
	require.NoError(t, DB.Model(&row).Update("next_attempt", 0).Error)
	stop := StartConsumeLogOutbox()
	t.Cleanup(stop)
	require.Eventually(t, func() bool {
		var n int64
		return DB.Model(&ConsumeLogOutbox{}).Count(&n).Error == nil && n == 0
	}, 3*time.Second, 10*time.Millisecond)
	stop()
	var logs []Log
	require.NoError(t, LOG_DB.Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, 42, logs[0].Quota)
}

func TestConsumeOutboxRecordPaths(t *testing.T) {
	setupConsumeOutbox(t, common.DatabaseTypeSQLite, true)
	require.NoError(t, DB.AutoMigrate(&User{}))
	require.NoError(t, DB.Create(&User{Id: 71, Username: "outbox-user"}).Error)
	params := RecordTaskBillingLogParams{UserId: 71, LogType: LogTypeRefund, Quota: 5}
	RecordTaskBillingLog(params)
	var count int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	stop := StartConsumeLogOutbox()
	t.Cleanup(stop)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(common.RequestIdKey, "shared")
	c.Set("username", "outbox-user")
	RemoteConsumeLogSink = func(_ *gin.Context, log *Log) bool { return log.Quota == 99 }
	RecordConsumeLog(c, 71, RecordConsumeLogParams{Quota: 99})
	for _, id := range []string{"a", "a", "b"} {
		RecordConsumeLog(c, 71, RecordConsumeLogParams{EventID: id, Quota: 10, PromptTokens: 7})
	}
	params.EventID = "refund"
	RecordTaskBillingLog(params)
	RecordTaskBillingLog(params)
	require.Eventually(t, func() bool {
		var n int64
		return DB.Model(&ConsumeLogOutbox{}).Count(&n).Error == nil && n == 0
	}, 3*time.Second, 10*time.Millisecond)
	stop()
	assert.False(t, ConsumeLogOutboxEnabled())
	var logs []Log
	require.NoError(t, LOG_DB.Find(&logs).Error)
	require.Len(t, logs, 4)
	var consumed int
	for _, log := range logs {
		if log.Type == LogTypeConsume {
			consumed++
			assert.Equal(t, "shared", log.RequestId)
			assert.Equal(t, 7, log.PromptTokens)
			assert.Equal(t, 10, log.Quota)
		} else {
			assert.Equal(t, LogTypeRefund, log.Type)
		}
	}
	assert.Equal(t, 2, consumed)
}

func TestConsumeOutboxEnqueueFailureAndClickHouse(t *testing.T) {
	setupConsumeOutbox(t, common.DatabaseTypeSQLite, true)
	require.NoError(t, DB.Migrator().DropTable(&ConsumeLogOutbox{}))
	stop := StartConsumeLogOutbox()
	t.Cleanup(stop)
	for range 2 {
		require.NoError(t, recordLocalBillingLog("fallback", &Log{Type: LogTypeConsume, Quota: 7}))
	}
	stop()
	var logs []Log
	require.NoError(t, LOG_DB.Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, 7, logs[0].Quota)

	// Exercise routing only. The underlying DB remains SQLite.
	oldType := common.LogDatabaseType()
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
	t.Cleanup(func() { common.SetLogDatabaseType(oldType) })
	stop = StartConsumeLogOutbox()
	t.Cleanup(stop)
	require.False(t, ConsumeLogOutboxEnabled())
	require.NoError(t, LOG_DB.Migrator().DropTable(&ConsumeLogReceipt{}))
	require.NoError(t, recordLocalBillingLog("direct", &Log{Type: LogTypeConsume, Quota: 11}))
	var direct Log
	require.NoError(t, LOG_DB.Where("quota = ?", 11).First(&direct).Error)
	assert.NotEmpty(t, direct.RequestId)
}
