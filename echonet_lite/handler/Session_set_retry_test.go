package handler

import (
	"context"
	"echonet-list/echonet_lite"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeDevice は送信フックとして使い、指定した回数だけ送信を「落とし」、
// それ以降は Set_Res / Get_Res を返す疑似デバイス。
// ネットワーク瞬断を模擬するために使う。
type fakeDevice struct {
	mu        sync.Mutex
	session   *Session
	dropUntil int                       // この回数ぶんの送信は応答しない（-1 なら永遠に応答しない）
	held      atomic.Bool               // true の間は応答しない（テストから瞬断の終わりを指示する）
	sendErr   func(n int) error         // n 回目の送信で返すエラー（nil なら成功）
	sendDelay func(n int) time.Duration // n 回目の送信にかかる時間
	sendTimes []time.Time
	sendTIDs  []echonet_lite.TIDType
}

func (f *fakeDevice) send(ip net.IP, msg *echonet_lite.ECHONETLiteMessage) error {
	f.mu.Lock()
	f.sendTimes = append(f.sendTimes, time.Now())
	f.sendTIDs = append(f.sendTIDs, msg.TID)
	n := len(f.sendTimes)
	drop := f.dropUntil < 0 || n <= f.dropUntil || f.held.Load()
	f.mu.Unlock()

	if f.sendDelay != nil {
		time.Sleep(f.sendDelay(n))
	}
	if f.sendErr != nil {
		if err := f.sendErr(n); err != nil {
			return err
		}
	}
	if drop {
		return nil
	}

	resp := &echonet_lite.ECHONETLiteMessage{
		TID:  msg.TID,
		SEOJ: msg.DEOJ,
		DEOJ: msg.SEOJ,
	}
	switch msg.ESV {
	case echonet_lite.ESVSetC:
		resp.ESV = echonet_lite.ESVSet_Res
		for _, p := range msg.Properties {
			resp.Properties = append(resp.Properties, echonet_lite.Property{EPC: p.EPC})
		}
	case echonet_lite.ESVGet:
		resp.ESV = echonet_lite.ESVGet_Res
		for _, p := range msg.Properties {
			resp.Properties = append(resp.Properties, echonet_lite.Property{EPC: p.EPC, EDT: []byte{0x30}})
		}
	}

	// 受信処理（MainLoop）と同じく、別 goroutine からディスパッチテーブル経由で届ける
	go func() {
		f.session.mu.RLock()
		entry, ok := f.session.dispatchTable[MakeKey(resp)]
		f.session.mu.RUnlock()
		if ok {
			_, _ = entry.Callback(ip, resp)
		}
	}()
	return nil
}

func (f *fakeDevice) sends() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Time(nil), f.sendTimes...)
}

func newRetryTestSession(t *testing.T, dropUntil int) (*Session, *fakeDevice) {
	t.Helper()
	s := createTestSession()
	s.dispatchTable = make(DispatchTable)
	s.MaxRetries = 7
	s.RetryInterval = 3 * time.Second
	s.SetRetryInterval = 40 * time.Millisecond
	s.SetRetryDeadline = 600 * time.Millisecond
	s.inflightSets = make(map[string]*inflightSet)
	f := &fakeDevice{session: s, dropUntil: dropUntil}
	s.sendHook = f.send
	t.Cleanup(s.cancel)
	return s, f
}

var retryTestDevice = echonet_lite.IPAndEOJ{
	IP:  net.ParseIP("192.0.2.10"),
	EOJ: echonet_lite.MakeEOJ(echonet_lite.HomeAirConditioner_ClassCode, 1),
}

func onProps() echonet_lite.Properties {
	return echonet_lite.Properties{{EPC: 0x80, EDT: []byte{0x30}}}
}

// SET は間隔を伸ばさず、固定間隔で再送し続ける（瞬断明けにすぐ届くように）
func TestSession_SetProperties_FixedIntervalRetry(t *testing.T) {
	s, f := newRetryTestSession(t, 6) // 6 回落として 7 回目で通る

	success, props, failed, err := s.SetProperties(context.Background(), retryTestDevice, onProps())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !success || len(props) != 1 || len(failed) != 0 {
		t.Fatalf("unexpected result: success=%v props=%v failed=%v", success, props, failed)
	}

	times := f.sends()
	if len(times) != 7 {
		t.Fatalf("expected 7 sends, got %d", len(times))
	}
	// 指数バックオフなら最後の間隔は 40ms*2^5 = 1.28s になる。固定間隔ならどの間隔も 40ms 前後
	for i := 1; i < len(times); i++ {
		gap := times[i].Sub(times[i-1])
		if gap > 150*time.Millisecond {
			t.Errorf("gap %d = %v, expected fixed interval around %v", i, gap, s.SetRetryInterval)
		}
	}
}

// SET は期限で諦め、専用のエラーを返す。デバイスをオフライン扱いにする通知は出さない
func TestSession_SetProperties_Deadline(t *testing.T) {
	s, f := newRetryTestSession(t, -1)
	timeoutCh := make(chan SessionTimeoutEvent, 10)
	s.TimeoutCh = timeoutCh

	start := time.Now()
	success, _, failed, err := s.SetProperties(context.Background(), retryTestDevice, onProps())
	elapsed := time.Since(start)

	if success {
		t.Fatal("expected failure")
	}
	var deadlineErr ErrSetDeadlineExceeded
	if !errors.As(err, &deadlineErr) {
		t.Fatalf("expected ErrSetDeadlineExceeded, got %T: %v", err, err)
	}
	if len(failed) != 1 || failed[0] != 0x80 {
		t.Errorf("expected failed EPC 0x80, got %v", failed)
	}
	if elapsed < s.SetRetryDeadline || elapsed > s.SetRetryDeadline+300*time.Millisecond {
		t.Errorf("elapsed %v, expected about %v", elapsed, s.SetRetryDeadline)
	}
	// 期限 600ms / 間隔 40ms なので 10 回以上は送っているはず（MaxRetries=7 では止まらない）
	if n := len(f.sends()); n < 10 {
		t.Errorf("expected at least 10 sends until deadline, got %d", n)
	}
	if deadlineErr.Attempts != len(f.sends()) {
		t.Errorf("Attempts = %d, sends = %d", deadlineErr.Attempts, len(f.sends()))
	}
	select {
	case ev := <-timeoutCh:
		t.Errorf("SET deadline must not emit a session timeout event, got %+v", ev)
	default:
	}
}

// 同じ機器・同じ値の SET が進行中なら、新たに送らず結果に相乗りする
func TestSession_SetProperties_CoalesceSameRequest(t *testing.T) {
	s, f := newRetryTestSession(t, 0)
	f.held.Store(true) // 2 本目が相乗りするまで応答しない

	type result struct {
		success bool
		err     error
	}
	results := make(chan result, 2)
	run := func(props echonet_lite.Properties) {
		success, _, _, err := s.SetProperties(context.Background(), retryTestDevice, props)
		results <- result{success, err}
	}

	// 2 プロパティを逆順で渡しても同じ SET とみなされること
	propsA := echonet_lite.Properties{{EPC: 0x80, EDT: []byte{0x30}}, {EPC: 0xB0, EDT: []byte{0x42}}}
	propsB := echonet_lite.Properties{{EPC: 0xB0, EDT: []byte{0x42}}, {EPC: 0x80, EDT: []byte{0x30}}}

	go run(propsA)
	waitUntil(t, func() bool { return len(f.sends()) >= 1 })
	go run(propsB)
	waitUntil(t, func() bool {
		s.mu.RLock()
		defer s.mu.RUnlock()
		for _, c := range s.inflightSets {
			if c.waiters == 1 {
				return true
			}
		}
		return false
	})
	f.held.Store(false) // 瞬断明け

	for range 2 {
		r := <-results
		if r.err != nil || !r.success {
			t.Errorf("unexpected result: %+v", r)
		}
	}

	f.mu.Lock()
	tids := append([]echonet_lite.TIDType(nil), f.sendTIDs...)
	f.mu.Unlock()
	for _, tid := range tids {
		if tid != tids[0] {
			t.Fatalf("expected a single SET stream, got TIDs %v", tids)
		}
	}

	// 完了後は相乗りの記録が残らない
	s.mu.RLock()
	remaining := len(s.inflightSets)
	s.mu.RUnlock()
	if remaining != 0 {
		t.Errorf("inflightSets should be empty after completion, got %d", remaining)
	}
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(time.Millisecond)
	}
}

// 再送時の送信エラーで諦めず、期限まで再送を続ける
func TestSession_SetProperties_ResendErrorKeepsRetrying(t *testing.T) {
	s, f := newRetryTestSession(t, 4)
	f.sendErr = func(n int) error {
		if n == 2 || n == 3 {
			return errors.New("sendto: network is unreachable")
		}
		return nil
	}

	success, _, _, err := s.SetProperties(context.Background(), retryTestDevice, onProps())
	if err != nil || !success {
		t.Fatalf("expected success after transient send errors, got success=%v err=%v", success, err)
	}
	if n := len(f.sends()); n != 5 {
		t.Errorf("expected 5 sends, got %d", n)
	}
}

// 期限は初回送信の前から数える（初回送信がブロックしても期限は延びない）
func TestSession_SetProperties_DeadlineIncludesInitialSend(t *testing.T) {
	s, f := newRetryTestSession(t, -1)
	f.sendDelay = func(n int) time.Duration {
		if n == 1 {
			return 300 * time.Millisecond
		}
		return 0
	}

	start := time.Now()
	_, _, _, err := s.SetProperties(context.Background(), retryTestDevice, onProps())
	elapsed := time.Since(start)

	var deadlineErr ErrSetDeadlineExceeded
	if !errors.As(err, &deadlineErr) {
		t.Fatalf("expected ErrSetDeadlineExceeded, got %T: %v", err, err)
	}
	// 期限 600ms。初回送信の 300ms を足して 900ms 近くになってはいけない
	if elapsed > s.SetRetryDeadline+200*time.Millisecond {
		t.Errorf("elapsed %v, expected about %v", elapsed, s.SetRetryDeadline)
	}
}

// 値が違う SET は相乗りせず、それぞれ送る
func TestSession_SetProperties_DifferentValueNotCoalesced(t *testing.T) {
	s, f := newRetryTestSession(t, 2)

	var wg sync.WaitGroup
	for _, edt := range []byte{0x30, 0x31} {
		wg.Add(1)
		go func(edt byte) {
			defer wg.Done()
			props := echonet_lite.Properties{{EPC: 0x80, EDT: []byte{edt}}}
			if _, _, _, err := s.SetProperties(context.Background(), retryTestDevice, props); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		}(edt)
	}
	wg.Wait()

	f.mu.Lock()
	tids := map[echonet_lite.TIDType]bool{}
	for _, tid := range f.sendTIDs {
		tids[tid] = true
	}
	f.mu.Unlock()
	if len(tids) != 2 {
		t.Errorf("expected 2 independent SET streams, got %d", len(tids))
	}
}

// GET は従来どおり指数バックオフ + 最大再送回数で諦める（SET の設定に影響されない）
func TestSession_GetProperties_KeepsBackoff(t *testing.T) {
	s, f := newRetryTestSession(t, -1)
	s.RetryInterval = 20 * time.Millisecond
	s.MaxRetries = 4
	s.TimeoutCh = make(chan SessionTimeoutEvent, 10)

	_, _, _, err := s.GetProperties(context.Background(), retryTestDevice, []echonet_lite.EPCType{0x80})
	var maxErr ErrMaxRetriesReached
	if !errors.As(err, &maxErr) {
		t.Fatalf("expected ErrMaxRetriesReached, got %T: %v", err, err)
	}

	times := f.sends()
	if len(times) != 4 { // 初回 + 再送 3 回
		t.Fatalf("expected 4 sends, got %d", len(times))
	}
	first := times[1].Sub(times[0])
	last := times[3].Sub(times[2])
	if last < first*2 {
		t.Errorf("expected growing intervals for GET, first=%v last=%v", first, last)
	}
}
