package network

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

func newLoopbackConnection(t *testing.T) *UDPConnection {
	t.Helper()
	conn, err := CreateUDPConnection(context.Background(), net.IPv4(127, 0, 0, 1), 0, nil, nil)
	if err != nil {
		t.Fatalf("UDPConnection の作成に失敗: %v", err)
	}
	return conn
}

func closeWithTimeout(t *testing.T, conn *UDPConnection) {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- conn.Close() }()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("接続のクローズに失敗: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close がデッドロックしました")
	}
}

// 監視 goroutine が終了前に c.mu を必要としても Close が完了することを確認する
func TestCloseDoesNotHoldLockWhileWaitingForMonitor(t *testing.T) {
	conn := newLoopbackConnection(t)
	ctx, cancel := context.WithCancel(context.Background())
	monitor := &NetworkMonitor{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	conn.networkMonitor = monitor

	go func() {
		defer close(monitor.done)
		<-ctx.Done()
		// monitorNetworkChanges の実行中に Close が呼ばれた状況を再現する
		conn.mu.Lock()
		conn.localIPs = nil
		conn.mu.Unlock()
	}()

	closeWithTimeout(t, conn)
	if conn.IsNetworkMonitorEnabled() {
		t.Error("Close 後もネットワーク監視が有効です")
	}
}

// 監視 goroutine の起動直後に Close しても完了することを確認する
func TestCloseImmediatelyAfterMonitorStart(t *testing.T) {
	// CI環境では net.Interfaces() が hang する可能性があるためスキップ
	if os.Getenv("CI") != "" || os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("スキップ: ネットワーク監視テストはCI環境では実行しません")
	}

	for range 200 {
		conn := newLoopbackConnection(t)
		if err := conn.initNetworkMonitor(context.Background()); err != nil {
			t.Fatalf("ネットワーク監視の初期化に失敗: %v", err)
		}
		closeWithTimeout(t, conn)
	}
}

// 監視 goroutine がインターフェース取得で止まっていても Close が完了することを確認する
func TestCloseReturnsWhenMonitorIsBlocked(t *testing.T) {
	conn := newLoopbackConnection(t)
	ctx, cancel := context.WithCancel(context.Background())
	// done を close しないことで、終了できない goroutine を再現する
	conn.networkMonitor = &NetworkMonitor{ctx: ctx, cancel: cancel, done: make(chan struct{})}

	closeWithTimeout(t, conn)
	if ctx.Err() == nil {
		t.Error("監視の context がキャンセルされていません")
	}
}
