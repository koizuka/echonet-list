package handler

import (
	"bytes"
	"context"
	"echonet-list/echonet_lite"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const refusedAlias = "リビング床暖房"

var refusedTestDevice = IPAndEOJ{
	IP:  net.ParseIP("192.0.2.20"),
	EOJ: echonet_lite.MakeEOJ(echonet_lite.FloorHeating_ClassCode, 3),
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// refusedLines は、別名を含む INFO 以上のログ行を返す
func (b *syncBuffer) refusedLines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var lines []string
	for line := range strings.Lines(b.buf.String()) {
		if strings.Contains(line, refusedAlias) {
			lines = append(lines, line)
		}
	}
	return lines
}

// newRefusingHandler は、GetPropertyMap にあるのに 0x95 の取得を拒否する機器と通信するハンドラーを作る
func newRefusingHandler(t *testing.T) (*CommunicationHandler, *syncBuffer) {
	t.Helper()
	s, _ := newRetryTestSession(t, 0)

	propMap := make(PropertyMap)
	for _, epc := range []EPCType{0x80, 0x95, echonet_lite.EPCGetPropertyMap} {
		propMap.Set(epc)
	}

	s.sendHook = func(ip net.IP, msg *echonet_lite.ECHONETLiteMessage) error {
		resp := &echonet_lite.ECHONETLiteMessage{
			TID: msg.TID, SEOJ: refusedTestDevice.EOJ, DEOJ: msg.SEOJ, ESV: echonet_lite.ESVGet_Res,
		}
		for _, p := range msg.Properties {
			prop := Property{EPC: p.EPC, EDT: []byte{0x30}}
			switch p.EPC {
			case 0x95:
				prop.EDT = nil
				resp.ESV = echonet_lite.ESVGet_SNA
			case echonet_lite.EPCGetPropertyMap:
				prop.EDT = propMap.Encode()
			}
			resp.Properties = append(resp.Properties, prop)
		}
		go func() {
			s.mu.RLock()
			entry, ok := s.dispatchTable[MakeKey(resp)]
			s.mu.RUnlock()
			if ok {
				_, _ = entry.Callback(ip, resp)
			}
		}()
		return nil
	}

	logs := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := &CommunicationHandler{
		session: s,
		ctx:     context.Background(),
		dataAccessor: &MockDataAccessorForUpdate{
			propertyMaps:  map[string]PropertyMap{refusedTestDevice.Key(): propMap},
			deviceStrings: map[string]string{refusedTestDevice.Key(): refusedAlias},
		},
	}
	return h, logs
}

func assertSingleRefusedInfo(t *testing.T, logs *syncBuffer) {
	t.Helper()
	lines := logs.refusedLines()
	if len(lines) != 1 {
		t.Fatalf("拒否のログは1行のはずが %d 行: %q", len(lines), lines)
	}
	name := EPCType(0x95).StringForClass(echonet_lite.FloorHeating_ClassCode)
	for _, want := range []string{"level=INFO", name} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("ログに %q がない: %s", want, lines[0])
		}
	}
	if !strings.HasPrefix(name, "95(") {
		t.Errorf("EPC のコードと名前が併記されていない: %s", name)
	}
}

// 起動時の取得と、その後の個別更新・手動取得で同じ拒否が続いても、ログは最初の1回だけ
func TestRefusedProperties_LoggedOnceAcrossPaths(t *testing.T) {
	h, logs := newRefusingHandler(t)

	if err := h.GetGetPropertyMap(refusedTestDevice); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool { return len(logs.refusedLines()) > 0 })
	assertSingleRefusedInfo(t, logs)

	propMap := h.dataAccessor.GetPropertyMap(refusedTestDevice, GetPropertyMap)
	h.processIndividualDevice(context.Background(), refusedTestDevice, propMap, 0, func(err error) { t.Error(err) })
	if _, err := h.GetProperties(refusedTestDevice, []EPCType{0x95}, true); err != nil {
		t.Fatal(err)
	}
	assertSingleRefusedInfo(t, logs)
}

// 一括更新で拒否された場合もログに残す
func TestRefusedProperties_LoggedForBroadcast(t *testing.T) {
	h, logs := newRefusingHandler(t)
	var mu sync.Mutex
	var firstErr error
	for range 2 {
		h.processBroadcastGroup(context.Background(), []IPAndEOJ{refusedTestDevice}, true, &mu, &firstErr)
	}
	if firstErr != nil {
		t.Fatal(firstErr)
	}
	assertSingleRefusedInfo(t, logs)
}

// 一括更新で要求したすべてのプロパティが拒否された場合も、エラーとは別にログに残す
func TestRefusedProperties_LoggedWhenBroadcastFullyRefused(t *testing.T) {
	h, logs := newRefusingHandler(t)
	onlyRefused := make(PropertyMap)
	onlyRefused.Set(0x95)
	h.dataAccessor.(*MockDataAccessorForUpdate).propertyMaps[refusedTestDevice.Key()] = onlyRefused

	var mu sync.Mutex
	var firstErr error
	h.processBroadcastGroup(context.Background(), []IPAndEOJ{refusedTestDevice}, true, &mu, &firstErr)
	if firstErr == nil {
		t.Error("1つも取得できなければエラーになるはず")
	}
	assertSingleRefusedInfo(t, logs)
}

// 拒否されたプロパティが後で取得できたら記録から外し、再び拒否されたときに改めて通知する
func TestSession_StartGetPropertiesWithRetry_ReportsNewlyFailedOnly(t *testing.T) {
	h, _ := newRefusingHandler(t)
	get := func() []EPCType {
		ch := make(chan []EPCType, 1)
		err := h.session.StartGetPropertiesWithRetry(context.Background(), refusedTestDevice, []EPCType{0x80, 0x95},
			func(_ IPAndEOJ, _ bool, _ Properties, failed []EPCType) (CallbackCompleteStatus, error) {
				ch <- failed
				return CallbackFinished, nil
			})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case failed := <-ch:
			return failed
		case <-time.After(2 * time.Second):
			t.Fatal("応答がない")
			return nil
		}
	}

	if got := get(); !slices.Equal(got, []EPCType{0x95}) {
		t.Errorf("初回: %v", got)
	}
	if got := get(); len(got) != 0 {
		t.Errorf("2回目は通知しないはず: %v", got)
	}
	h.session.updateFailedEPCs(refusedTestDevice, Properties{{EPC: 0x95, EDT: []byte{10, 50}}}, nil)
	if got := get(); !slices.Equal(got, []EPCType{0x95}) {
		t.Errorf("回復後の再拒否: %v", got)
	}
}
