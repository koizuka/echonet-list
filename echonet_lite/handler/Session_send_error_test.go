package handler

import (
	"context"
	"echonet-list/echonet_lite"
	"errors"
	"testing"
	"time"
)

// macOS では、ARP で相手が見つからないと sendto 自体が EHOSTDOWN / EHOSTUNREACH を返す。
// 送信エラーで再送を打ち切るとタイムアウト通知（オフライン判定）に至らず、
// IP 変更の追従（旧 IP の削除）が永遠にスキップされる (#1036)。
var errHostDown = errors.New("sendto: host is down")

func alwaysHostDown(int) error { return errHostDown }

func expectTimeoutEvent(t *testing.T, ch <-chan SessionTimeoutEvent) {
	t.Helper()
	select {
	case ev := <-ch:
		if ev.Type != SessionTimeoutMaxRetries || ev.Device.Key() != retryTestDevice.Key() {
			t.Errorf("unexpected timeout event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected a session timeout event (device should become offline)")
	}
}

// GET は送信エラーが続いても最大再送回数まで続け、タイムアウト通知を出す
func TestSession_GetProperties_SendErrorsLeadToTimeout(t *testing.T) {
	s, f := newRetryTestSession(t, -1)
	s.RetryInterval = 10 * time.Millisecond
	s.MaxRetries = 4
	timeoutCh := make(chan SessionTimeoutEvent, 10)
	s.TimeoutCh = timeoutCh
	f.sendErr = alwaysHostDown

	_, _, _, err := s.GetProperties(context.Background(), retryTestDevice, []echonet_lite.EPCType{0x80})

	var maxErr ErrMaxRetriesReached
	if !errors.As(err, &maxErr) {
		t.Fatalf("expected ErrMaxRetriesReached, got %T: %v", err, err)
	}
	if n := len(f.sends()); n != 4 {
		t.Errorf("expected 4 sends (initial + 3 retries), got %d", n)
	}
	expectTimeoutEvent(t, timeoutCh)
}

// GET は一時的な送信エラー（初回を含む）のあとに応答があれば成功する
func TestSession_GetProperties_RecoversAfterSendErrors(t *testing.T) {
	s, f := newRetryTestSession(t, 2)
	s.RetryInterval = 10 * time.Millisecond
	f.sendErr = func(n int) error {
		if n <= 2 {
			return errHostDown
		}
		return nil
	}

	success, props, _, err := s.GetProperties(context.Background(), retryTestDevice, []echonet_lite.EPCType{0x80})
	if err != nil || !success || len(props) != 1 {
		t.Fatalf("expected success, got success=%v props=%v err=%v", success, props, err)
	}
}

// SET も初回の送信エラーで諦めず、期限まで再送を続ける
func TestSession_SetProperties_InitialSendErrorKeepsRetrying(t *testing.T) {
	s, f := newRetryTestSession(t, 1)
	f.sendErr = func(n int) error {
		if n == 1 {
			return errHostDown
		}
		return nil
	}

	success, _, _, err := s.SetProperties(context.Background(), retryTestDevice, onProps())
	if err != nil || !success {
		t.Fatalf("expected success, got success=%v err=%v", success, err)
	}
}

// StartGetPropertiesWithRetry も送信エラーで黙って止まらず、最大再送回数でタイムアウト通知を出す。
// 終わったあとはコールバックの登録も残さない
func TestSession_StartGetPropertiesWithRetry_SendErrorsLeadToTimeout(t *testing.T) {
	s, f := newRetryTestSession(t, -1)
	s.RetryInterval = 10 * time.Millisecond
	s.MaxRetries = 4
	timeoutCh := make(chan SessionTimeoutEvent, 10)
	s.TimeoutCh = timeoutCh
	f.sendErr = alwaysHostDown

	err := s.StartGetPropertiesWithRetry(context.Background(), retryTestDevice, []echonet_lite.EPCType{0x80},
		func(echonet_lite.IPAndEOJ, bool, echonet_lite.Properties, []echonet_lite.EPCType) (CallbackCompleteStatus, error) {
			t.Error("callback must not be called without a response")
			return CallbackFinished, nil
		})
	if err != nil {
		t.Fatalf("send errors should not be returned immediately, got %v", err)
	}

	expectTimeoutEvent(t, timeoutCh)
	if n := len(f.sends()); n != 4 {
		t.Errorf("expected 4 sends (initial + 3 retries), got %d", n)
	}
	waitUntil(t, func() bool {
		s.mu.RLock()
		defer s.mu.RUnlock()
		return len(s.dispatchTable) == 0
	})
}

// 同一 IP・同一クラスの複数インスタンスへのブロードキャスト GET も、送信エラーで打ち切らず、
// 各インスタンスをタイムアウト通知まで持っていく（床暖房 4 台が同じ IP にいるケース）
func TestSession_GetPropertiesBroadcast_SendErrorsLeadToTimeout(t *testing.T) {
	s, f := newRetryTestSession(t, -1)
	s.RetryInterval = 10 * time.Millisecond
	s.MaxRetries = 3
	timeoutCh := make(chan SessionTimeoutEvent, 10)
	s.TimeoutCh = timeoutCh
	f.sendErr = alwaysHostDown

	devices := []echonet_lite.IPAndEOJ{
		{IP: retryTestDevice.IP, EOJ: echonet_lite.MakeEOJ(echonet_lite.FloorHeating_ClassCode, 1)},
		{IP: retryTestDevice.IP, EOJ: echonet_lite.MakeEOJ(echonet_lite.FloorHeating_ClassCode, 2)},
	}
	results, err := s.GetPropertiesBroadcast(context.Background(), devices, []echonet_lite.EPCType{0x80})
	if err != nil {
		t.Fatalf("send errors should not abort the broadcast, got %v", err)
	}
	for _, r := range results {
		if r.Error == nil {
			t.Errorf("expected an error result for %v", r.Device)
		}
	}

	timedOut := map[string]bool{}
	for range devices {
		select {
		case ev := <-timeoutCh:
			timedOut[ev.Device.Key()] = true
		case <-time.After(2 * time.Second):
			t.Fatal("expected a timeout event for each instance")
		}
	}
	for _, d := range devices {
		if !timedOut[d.Key()] {
			t.Errorf("no timeout event for %v", d)
		}
	}
}

// タイムアウトが確定したあとに、受信側（MainLoop）が先に取り出していた古いコールバックが
// 呼ばれても、応答として処理しない（タイムアウトと応答はどちらか一方だけ）
func TestSession_StartGetPropertiesWithRetry_LateResponseAfterTimeoutIgnored(t *testing.T) {
	s, f := newRetryTestSession(t, -1)
	s.RetryInterval = 10 * time.Millisecond
	s.MaxRetries = 3
	timeoutCh := make(chan SessionTimeoutEvent, 10)
	s.TimeoutCh = timeoutCh

	called := make(chan struct{}, 1)
	if err := s.StartGetPropertiesWithRetry(context.Background(), retryTestDevice, []echonet_lite.EPCType{0x80},
		func(echonet_lite.IPAndEOJ, bool, echonet_lite.Properties, []echonet_lite.EPCType) (CallbackCompleteStatus, error) {
			called <- struct{}{}
			return CallbackFinished, nil
		}); err != nil {
		t.Fatal(err)
	}

	// MainLoop がディスパッチテーブルから取り出した状態を再現する
	waitUntil(t, func() bool { return len(f.sends()) >= 1 })
	s.mu.RLock()
	var snapshot Entry
	for _, e := range s.dispatchTable {
		snapshot = e
	}
	s.mu.RUnlock()
	if snapshot.Callback == nil {
		t.Fatal("callback should be registered")
	}

	expectTimeoutEvent(t, timeoutCh)

	// 遅れて届いた応答
	late := &echonet_lite.ECHONETLiteMessage{
		SEOJ:       retryTestDevice.EOJ,
		ESV:        echonet_lite.ESVGet_Res,
		Properties: echonet_lite.Properties{{EPC: 0x80, EDT: []byte{0x30}}},
	}
	_, _ = snapshot.Callback(retryTestDevice.IP, late)

	select {
	case <-called:
		t.Error("callback must not run after the request has timed out")
	case <-time.After(50 * time.Millisecond):
	}
}
