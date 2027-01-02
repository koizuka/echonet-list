package handler

import (
	"context"
	"crypto/rand"
	"echonet-list/echonet_lite"
	"echonet-list/echonet_lite/network"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	mathrand "math/rand"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SessionTimeoutType はセッションタイムアウトの種類を表す型
type SessionTimeoutType int

const (
	SessionTimeoutMaxRetries SessionTimeoutType = iota // 最大再送回数に達した
)

// SessionTimeoutEvent はセッションタイムアウトに関するイベントを表す構造体
type SessionTimeoutEvent struct {
	Device echonet_lite.IPAndEOJ // タイムアウトが発生したデバイス
	Type   SessionTimeoutType    // タイムアウトの種類
	Error  error                 // エラー情報
}

// ErrMaxRetriesReached は最大再送回数に達したことを示すエラー
type ErrMaxRetriesReached struct {
	startedAt     time.Time
	MaxRetries    int
	Device        echonet_lite.IPAndEOJ
	TotalDuration time.Duration
	RetryInterval time.Duration
}

func (e ErrMaxRetriesReached) Error() string {
	return fmt.Sprintf("maximum retries reached (%d) for device %v after %v (retry interval: %v)",
		e.MaxRetries, e.Device, e.TotalDuration, e.RetryInterval)
}

// ErrSetDeadlineExceeded は SET が期限内に応答を得られなかったことを示すエラー
type ErrSetDeadlineExceeded struct {
	Device   echonet_lite.IPAndEOJ
	Deadline time.Duration
	Attempts int // 初回送信を含む送信回数
}

func (e ErrSetDeadlineExceeded) Error() string {
	return fmt.Sprintf("no response to set request for device %v within %v (%d attempts)",
		e.Device, e.Deadline, e.Attempts)
}

// ジッタ計算用の定数
const (
	JitterPercentage   = 0.3              // ±30%のジッタ
	MinIntervalRatio   = 0.5              // 最小間隔は基準値の50%
	MaxDelayMultiplier = 5                // 同一IP遅延の最大倍率
	BackoffMultiplier  = 2.0              // Exponential backoffの倍率
	MaxRetryInterval   = 60 * time.Second // 最大リトライ間隔

	// ユーザー操作 (SET) 用の再送設定。
	// ネットワーク瞬断（実測で大半が 30 秒以内に明ける）をまたぐため、間隔を伸ばさずに期限まで粘る。
	// 固定間隔なら不通が明けた直後に次の送信が届く。
	DefaultSetRetryInterval  = 2 * time.Second
	DefaultSetRetryDeadline  = 24 * time.Second
	SetRetryJitterPercentage = 0.1 // ±10%（固定間隔を大きく崩さない程度）
)

// ブロードキャストアドレスの設定
var BroadcastIP = network.GetIPv4BroadcastIP()

type Key struct {
	TID echonet_lite.TIDType
}

func MakeKey(msg *echonet_lite.ECHONETLiteMessage) Key {
	return Key{msg.TID}
}

type CallbackCompleteStatus int // プロパティコールバック完了ステータス
const (
	CallbackFinished CallbackCompleteStatus = iota
	CallbackContinue
)

type CallbackFunc func(net.IP, *echonet_lite.ECHONETLiteMessage) (CallbackCompleteStatus, error)
type PersistentCallbackFunc func(net.IP, *echonet_lite.ECHONETLiteMessage) error

type Entry struct {
	ESVs     []echonet_lite.ESVType
	Callback CallbackFunc
}

type DispatchTable map[Key]Entry

func (dt DispatchTable) Register(key Key, ESVs []echonet_lite.ESVType, callback CallbackFunc) {
	dt[key] = Entry{ESVs, callback}
}

func (dt DispatchTable) Unregister(key Key) {
	delete(dt, key)
}

type Session struct {
	mu               sync.RWMutex
	dispatchTable    DispatchTable
	receiveCallback  PersistentCallbackFunc
	infCallback      PersistentCallbackFunc
	tid              echonet_lite.TIDType
	eoj              echonet_lite.EOJ
	conn             *network.UDPConnection
	MulticastIP      net.IP
	Debug            bool
	ctx              context.Context                   // コンテキスト
	cancel           context.CancelFunc                // コンテキストのキャンセル関数
	MaxRetries       int                               // 最大再送回数（GET 等）
	RetryInterval    time.Duration                     // 再送間隔（GET 等、指数バックオフの初期値）
	SetRetryInterval time.Duration                     // SET の再送間隔（固定）
	SetRetryDeadline time.Duration                     // SET を諦めるまでの期限（初回送信から）
	TimeoutCh        chan SessionTimeoutEvent          // タイムアウト通知用チャンネル
	failedEPCs       map[string][]echonet_lite.EPCType // 失敗したEPCsを保持するマップ
	IsOfflineFunc    func(echonet_lite.IPAndEOJ) bool  // デバイスがオフラインかどうかを判定する関数（オプショナル）
	rng              *mathrand.Rand                    // スレッドセーフな乱数生成器

	// INFメッセージ受信によるデバイス生存確認
	lastNodeActivity map[string]time.Time // IP-level evidence, independent of per-EOJ INF retry resets
	aliveMu          sync.RWMutex         // lastAliveTime用の排他制御
	lastAliveTime    map[string]time.Time // デバイスキー -> 最終生存確認時刻

	// 進行中の SET（同じ機器・同じ値の重複送信を防ぐ）。mu で保護
	inflightSets map[string]*inflightSet

	// テスト用の送信フック（nil なら UDP で送信する）
	sendHook func(ip net.IP, msg *echonet_lite.ECHONETLiteMessage) error
}

// inflightSet は進行中の SET 1 件と、その結果を表す。
// done が閉じられた後に結果フィールドを読む
type inflightSet struct {
	done              chan struct{}
	waiters           int // 相乗りしている呼び出しの数（mu で保護）
	success           bool
	successProperties echonet_lite.Properties
	failedEPCs        []echonet_lite.EPCType
	err               error
}

// retryPolicy は応答待ちの再送方法を表す
type retryPolicy struct {
	// fixedInterval > 0 なら固定間隔で再送し、deadline で諦める（SET 用）。
	// 0 なら指数バックオフで再送し、MaxRetries で諦める（GET 等）
	fixedInterval time.Duration
	deadline      time.Duration
	// start は初回送信の直前の時刻（deadline の起点）。sendRequestWithContext が設定する。
	// ゼロなら応答待ちを始めた時刻を使う
	start time.Time
}

// IsLocalIP は指定されたIPアドレスが自身のローカルIPのいずれかと一致するかを確認します
func (s *Session) IsLocalIP(ip net.IP) bool {
	return s.conn.IsLocalIP(ip)
}

// makeAliveKey はデバイスの生存確認用キー文字列を生成する
// 形式: "IP:ClassCode:InstanceCode" (例: "192.168.1.100:0291:01")
func makeAliveKey(device echonet_lite.IPAndEOJ) string {
	return fmt.Sprintf("%s:%04X:%02X", device.IP.String(), uint16(device.EOJ.ClassCode()), device.EOJ.InstanceCode())
}

func (s *Session) recordNodeActivity(ip net.IP) {
	s.aliveMu.Lock()
	defer s.aliveMu.Unlock()
	if s.lastNodeActivity == nil {
		s.lastNodeActivity = make(map[string]time.Time)
	}
	s.lastNodeActivity[ip.String()] = time.Now()
}

func (s *Session) nodeActiveSince(ip net.IP, start time.Time) bool {
	s.aliveMu.RLock()
	defer s.aliveMu.RUnlock()
	return !start.IsZero() && s.lastNodeActivity[ip.String()].After(start)
}

// SignalDeviceAlive はデバイスが生存していることを記録する
// INFメッセージを受信した際に呼び出され、リトライ中のタイムアウト判定に使用される
func (s *Session) SignalDeviceAlive(device echonet_lite.IPAndEOJ) {
	s.recordNodeActivity(device.IP)
	s.aliveMu.Lock()
	defer s.aliveMu.Unlock()
	key := makeAliveKey(device)
	s.lastAliveTime[key] = time.Now()
	slog.Info("デバイス生存確認を記録", "key", key)
}

// getLastAliveTime はデバイスの最終生存確認時刻を取得する
// 記録がない場合はゼロ値を返す
func (s *Session) getLastAliveTime(device echonet_lite.IPAndEOJ) time.Time {
	s.aliveMu.RLock()
	defer s.aliveMu.RUnlock()
	key := makeAliveKey(device)
	return s.lastAliveTime[key]
}

// calculateRetryIntervalWithJitter は、再送間隔にジッタを加えた値を返します
// ジッタは基準値の±30%の範囲でランダムに決定されます
// retryCount: 0から始まるリトライ回数（0は初回のリトライ）
func (s *Session) calculateRetryIntervalWithJitter(retryCount int) time.Duration {
	// 入力検証: RetryIntervalが正の値であることを確認
	if s.RetryInterval <= 0 {
		slog.Warn("RetryIntervalが無効な値です。デフォルト値を使用", "interval", s.RetryInterval)
		return 3 * time.Second // デフォルト値
	}

	// Exponential backoffを適用: baseInterval * (BackoffMultiplier ^ retryCount)
	baseInterval := s.RetryInterval
	for i := 0; i < retryCount; i++ {
		baseInterval = time.Duration(float64(baseInterval) * BackoffMultiplier)
		// 最大値を超えないようにする
		baseInterval = min(baseInterval, MaxRetryInterval)
	}

	// スレッドセーフな乱数生成（crypto/randを使用）
	s.mu.Lock()
	defer s.mu.Unlock()

	// 初期化されていない場合は乱数生成器を作成
	if s.rng == nil {
		// crypto/randを使って安全なシードを生成
		seedBig, err := rand.Int(rand.Reader, big.NewInt(1<<62))
		if err != nil {
			// crypto/randが失敗した場合は時刻ベースのシード
			s.rng = mathrand.New(mathrand.NewSource(time.Now().UnixNano()))
		} else {
			s.rng = mathrand.New(mathrand.NewSource(seedBig.Int64()))
		}
	}

	// ±30%のジッタを計算（定数を使用）
	jitterRange := float64(baseInterval) * JitterPercentage
	// -30% から +30% の範囲でランダムな値を生成
	jitter := (s.rng.Float64() - 0.5) * 2 * jitterRange

	// 基準値にジッタを加算
	intervalWithJitter := time.Duration(float64(baseInterval) + jitter)

	// 最小値を基準値の50%に設定（極端に短い間隔を防ぐ）
	minInterval := time.Duration(float64(baseInterval) * MinIntervalRatio)
	intervalWithJitter = max(intervalWithJitter, minInterval)

	return intervalWithJitter
}

// fixedIntervalWithJitter は固定間隔に小さなジッタ（±SetRetryJitterPercentage）を加えた値を返す
func (s *Session) fixedIntervalWithJitter(interval time.Duration) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rng == nil {
		s.rng = mathrand.New(mathrand.NewSource(time.Now().UnixNano()))
	}
	jitter := (s.rng.Float64() - 0.5) * 2 * float64(interval) * SetRetryJitterPercentage
	return time.Duration(float64(interval) + jitter)
}

// SetTimeoutChannel はタイムアウト通知用チャンネルを設定する
func (s *Session) SetTimeoutChannel(ch chan SessionTimeoutEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.TimeoutCh = ch
}

func CreateSession(ctx context.Context, ip net.IP, EOJ echonet_lite.EOJ, debug bool, networkMonitorConfig *network.NetworkMonitorConfig, isOfflineFunc func(echonet_lite.IPAndEOJ) bool) (*Session, error) {
	// タイムアウトなしのコンテキストを作成（キャンセルのみ可能）
	sessionCtx, cancel := context.WithCancel(ctx)

	multicastIP := echonet_lite.ECHONETLiteMulticastIPv4

	conn, err := network.CreateUDPConnection(sessionCtx, ip, echonet_lite.ECHONETLitePort, multicastIP, networkMonitorConfig)
	if err != nil {
		cancel() // エラーの場合はコンテキストをキャンセル
		return nil, err
	}
	return &Session{
		dispatchTable:    make(DispatchTable),
		tid:              echonet_lite.TIDType(1),
		eoj:              EOJ,
		conn:             conn,
		MulticastIP:      multicastIP,
		Debug:            debug,
		ctx:              sessionCtx,
		cancel:           cancel,
		MaxRetries:       7,               // デフォルトの最大再送回数（指数バックオフで約2分のタイムアウト、応答の遅い冷蔵庫などに対応）
		RetryInterval:    3 * time.Second, // デフォルトの再送間隔
		SetRetryInterval: DefaultSetRetryInterval,
		SetRetryDeadline: DefaultSetRetryDeadline,
		failedEPCs:       make(map[string][]echonet_lite.EPCType),
		IsOfflineFunc:    isOfflineFunc,
		lastAliveTime:    make(map[string]time.Time),
		inflightSets:     make(map[string]*inflightSet),
	}, nil
}

func (s *Session) OnInf(callback PersistentCallbackFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.infCallback = callback
}

func (s *Session) OnReceive(callback PersistentCallbackFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.receiveCallback = callback
}

func (s *Session) MainLoop() {

	for {
		// DispatchTableがnilかどうかをロックして確認
		s.mu.RLock()
		dt := s.dispatchTable
		isNil := dt == nil
		s.mu.RUnlock()

		if isNil {
			break
		}

		// コンテキストがキャンセルされていないか確認
		select {
		case <-s.ctx.Done():
			return
		default:
			// 継続
		}

		// タイムアウトなしでコンテキストを作成（キャンセルのみ可能）
		receiveCtx, cancel := context.WithCancel(s.ctx)
		data, addr, err := s.conn.Receive(receiveCtx)
		cancel() // 必ずキャンセルする

		if err != nil {
			// コンテキストのキャンセルまたはタイムアウトの場合
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				// タイムアウトの場合は次の受信を待つ
				continue
			}

			// 接続が閉じられた場合
			if err.Error() == "use of closed network connection" {
				slog.Info("受信終了: 接続が閉じられました")
				break
			}

			// その他のネットワークエラー
			// net.Error.Temporary()はdeprecatedなので、特定のエラータイプで判断する
			if errors.Is(err, net.ErrClosed) {
				// 接続が閉じられた場合
				slog.Info("受信終了: 接続が閉じられました")
				break
			}

			// エラーログを記録
			slog.Error("データ受信中にエラーが発生", "err", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}

		if len(data) == 0 {
			// データが空の場合は次の受信を待つ
			continue
		}

		if s.Debug {
			hexDump := hex.EncodeToString(data)
			slog.Debug("受信データ(hex)", "addr", addr, "hex", hexDump)
		}

		msg, err := echonet_lite.ParseECHONETLiteMessage(data)
		if err != nil {
			slog.Error("パケット解析エラー", "err", err)
			continue
		}

		if s.Debug {
			fmt.Printf("応答を受信: %s から --- %v\n", addr, msg)
		}

		switch msg.ESV {
		case echonet_lite.ESVSet_Res, echonet_lite.ESVSetI_SNA, echonet_lite.ESVSetC_SNA,
			echonet_lite.ESVGet_Res, echonet_lite.ESVGet_SNA,
			echonet_lite.ESVINFC_Res,
			echonet_lite.ESVINF_REQ_SNA,
			echonet_lite.ESVSetGet_Res, echonet_lite.ESVSetGet_SNA:
			// Late responses still prove reachability after the request callback expires.
			s.recordNodeActivity(addr.IP)
			// Get the callback while holding the lock
			s.mu.RLock()
			key := MakeKey(msg)
			entry, ok := s.dispatchTable[key]
			s.mu.RUnlock()

			// Execute callback outside the lock
			if ok {
				for _, esv := range entry.ESVs {
					if esv == msg.ESV {
						var complete CallbackCompleteStatus
						complete, err = entry.Callback(addr.IP, msg)
						if complete == CallbackFinished {
							s.UnregisterCallback(key)
						}
						break
					}
				}
			}
			if err != nil {
				slog.Error("ディスパッチエラー", "err", err)
			}
		case echonet_lite.ESVINF, echonet_lite.ESVINFC:
			// Get the callback while holding the lock
			s.mu.RLock()
			callback := s.infCallback
			s.mu.RUnlock()

			// Execute callback outside the lock
			if callback != nil {
				err = callback(addr.IP, msg)
				if err != nil {
					slog.Error("Infコールバックエラー", "err", err)
				}
			}
		case echonet_lite.ESVGet, echonet_lite.ESVSetC, echonet_lite.ESVSetI, echonet_lite.ESVINF_REQ:
			s.mu.RLock()
			callback := s.receiveCallback
			s.mu.RUnlock()
			if callback != nil {
				err = callback(addr.IP, msg)
				if err != nil {
					slog.Error("ReceiveCallbackエラー", "DEOJ", msg.DEOJ, "err", err)
				}
			}
		}
	}
}

func (s *Session) Close() error {
	s.mu.Lock()
	s.dispatchTable = nil // まずディスパッチテーブルをクリアして新しい処理を停止

	// コンテキストをキャンセル
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()

	// コネクションを閉じてエラーを返す
	if err := s.conn.Close(); err != nil {
		return fmt.Errorf("failed to close connection: %w", err)
	}

	return nil
}

func (s *Session) newTID() echonet_lite.TIDType {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tid++
	return s.tid
}

func (s *Session) registerCallback(key Key, ESVs []echonet_lite.ESVType, callback CallbackFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dispatchTable.Register(key, ESVs, callback)
}

func (s *Session) sendMessage(ip net.IP, msg *echonet_lite.ECHONETLiteMessage) error {
	if s.sendHook != nil {
		return s.sendHook(ip, msg)
	}
	if _, err := s.conn.SendTo(ip, msg.Encode()); err != nil {
		// 相手が LAN から消えていると OS によっては毎回エラーになる（macOS の EHOSTDOWN 等）。
		// 再送の経路では応答なしと同じに扱い、最終的なタイムアウト（オフライン判定）で知らせるので、
		// ここでは Web UI へ通知されるレベル（Warn 以上）にしない
		slog.Info("パケット送信エラー", "ip", ip, "err", err)
		return err
	}
	if s.Debug {
		fmt.Printf("パケットを送信: %v へ --- %v\n", ip, msg)
	}
	return nil
}

func (s *Session) SendResponse(ip net.IP, msg *echonet_lite.ECHONETLiteMessage, ESV echonet_lite.ESVType, property echonet_lite.Properties, setGetProperty echonet_lite.Properties) error {
	msgSend := &echonet_lite.ECHONETLiteMessage{
		TID:              msg.TID,
		SEOJ:             msg.DEOJ,
		DEOJ:             msg.SEOJ,
		ESV:              ESV,
		Properties:       property,
		SetGetProperties: setGetProperty,
	}
	return s.sendMessage(ip, msgSend)
}

func (s *Session) Broadcast(SEOJ echonet_lite.EOJ, ESV echonet_lite.ESVType, property echonet_lite.Properties) error {
	msg := &echonet_lite.ECHONETLiteMessage{
		TID:        s.newTID(),
		SEOJ:       SEOJ,
		DEOJ:       echonet_lite.NodeProfileObject,
		ESV:        ESV,
		Properties: property,
	}
	ip := s.MulticastIP
	if ip == nil {
		ip = BroadcastIP
	}
	return s.sendMessage(ip, msg)
}

// GetPropertiesCallbackFunc はプロパティ取得のコールバック関数の型。
type GetPropertiesCallbackFunc func(device echonet_lite.IPAndEOJ, success bool, properties echonet_lite.Properties, FailedEPCs []echonet_lite.EPCType) (CallbackCompleteStatus, error)

func (s *Session) CreateGetPropertyMessage(device echonet_lite.IPAndEOJ, EPCs []echonet_lite.EPCType) *echonet_lite.ECHONETLiteMessage {
	props := make([]echonet_lite.Property, 0, len(EPCs))
	for _, epc := range EPCs {
		props = append(props, echonet_lite.Property{EPC: epc})
	}
	return &echonet_lite.ECHONETLiteMessage{
		TID:        s.newTID(),
		SEOJ:       s.eoj,
		DEOJ:       device.EOJ,
		ESV:        echonet_lite.ESVGet,
		Properties: props,
	}
}

func (s *Session) prepareStartGetProperties(device echonet_lite.IPAndEOJ, EPCs []echonet_lite.EPCType, callback GetPropertiesCallbackFunc) (*echonet_lite.ECHONETLiteMessage, Key) {
	msg := s.CreateGetPropertyMessage(device, EPCs)
	key := MakeKey(msg)
	s.registerCallback(key, msg.ESV.ResponseESVs(), func(ip net.IP, msg *echonet_lite.ECHONETLiteMessage) (CallbackCompleteStatus, error) {
		device := echonet_lite.IPAndEOJ{IP: ip, EOJ: msg.SEOJ}
		if msg.ESV == echonet_lite.ESVGet_Res {
			return callback(device, true, msg.Properties, nil)
		}
		// Getは EDT=nilが失敗
		successProperties := make(echonet_lite.Properties, 0, len(msg.Properties))
		failedEPCs := make([]echonet_lite.EPCType, 0, len(msg.Properties))
		for _, p := range msg.Properties {
			if p.EDT != nil {
				successProperties = append(successProperties, p)
			} else {
				failedEPCs = append(failedEPCs, p.EPC)
			}
		}
		return callback(device, false, successProperties, failedEPCs)
	})
	return msg, key
}

func (s *Session) StartGetProperties(device echonet_lite.IPAndEOJ, EPCs []echonet_lite.EPCType, callback GetPropertiesCallbackFunc) (Key, error) {
	msg, key := s.prepareStartGetProperties(device, EPCs, callback)
	if err := s.sendMessage(device.IP, msg); err != nil {
		return Key{}, err
	}
	return key, nil
}

// StartGetPropertiesWithRetry は、プロパティ取得を行い、タイムアウトした場合は go routineで再試行する
// callback の FailedEPCs には、GetProperties と同じく、今回新たに失敗したものだけを渡す
func (s *Session) StartGetPropertiesWithRetry(ctx1 context.Context, device echonet_lite.IPAndEOJ, EPCs []echonet_lite.EPCType, callback GetPropertiesCallbackFunc) error {
	desc := fmt.Sprintf("StartGetPropertiesWithRetry(%v, %v)", device, EPCs)

	ctx, cancel := context.WithCancel(ctx1)

	// 応答とタイムアウトは、先に起きたほうだけを結果にする。
	// 受信側（MainLoop）はコールバックをテーブルから取り出してから呼ぶので、
	// 登録を解除しただけでは、タイムアウト確定後に古いコールバックが呼ばれることがある
	var settled atomic.Bool
	startedAt := time.Now()

	msg, key := s.prepareStartGetProperties(device, EPCs, func(device echonet_lite.IPAndEOJ, success bool, properties echonet_lite.Properties, FailedEPCs []echonet_lite.EPCType) (CallbackCompleteStatus, error) {
		if !settled.CompareAndSwap(false, true) {
			return CallbackFinished, nil // すでにタイムアウトで確定している
		}
		cancel()
		_, err := callback(device, success, properties, s.updateFailedEPCs(device, properties, FailedEPCs))
		return CallbackFinished, err
	})

	// 送信エラーは応答なしと同じに扱い、再送を続ける（最大回数でタイムアウト通知→オフライン判定）
	_ = s.sendMessage(device.IP, msg)

	go func() {
		defer cancel() // ゴルーチン終了時にキャンセル

		// 再送カウンタ
		retryCount := 0

		// 初回のタイマーをジッタ付きで作成
		intervalWithJitter := s.calculateRetryIntervalWithJitter(0)
		timer := time.NewTimer(intervalWithJitter)
		defer timer.Stop()

		for {
			select {
			case <-ctx.Done():
				s.UnregisterCallback(key)

				if retryCount > 0 {
					slog.Info("リトライ後に完了", "desc", desc, "retryCount", retryCount)
				}
				return

			case <-timer.C:
				// タイムアウトした場合
				retryCount++

				if retryCount >= s.MaxRetries {
					// 最大再送回数に達した場合
					s.UnregisterCallback(key)
					if settled.CompareAndSwap(false, true) {
						_ = s.notifyDeviceTimeout(device, startedAt)
					}
					return
				}

				// 次の再送間隔をジッタ付きで計算 (retryCountをパラメータとして渡す)
				nextInterval := s.calculateRetryIntervalWithJitter(retryCount)

				// ログ出力（ジッタ付き間隔も表示）
				slog.Info("リクエストを再送します", "desc", desc, "retry", retryCount, "maxRetries", s.MaxRetries, "nextInterval", nextInterval)
				// fmt.Printf("%v: リクエストを再送します (試行 %d/%d)\n", desc, retryCount, s.MaxRetries) // DEBUG

				// 再送（送信エラーは応答なしと同じに扱い、最大回数まで続ける）
				_ = s.sendMessage(device.IP, msg)

				// タイマーをジッタ付き間隔でリセット
				timer.Reset(nextInterval)
			}
		}
	}()
	return nil
}

// notifyDeviceTimeout - デバイスタイムアウトを詳細情報付きで通知
func (s *Session) notifyDeviceTimeout(device echonet_lite.IPAndEOJ, startedAt time.Time) error {
	totalDuration := time.Since(startedAt)
	maxRetriesErr := ErrMaxRetriesReached{
		startedAt:     startedAt,
		MaxRetries:    s.MaxRetries,
		Device:        device,
		TotalDuration: totalDuration,
		RetryInterval: s.RetryInterval,
	}
	if s.TimeoutCh != nil {
		select {
		case s.TimeoutCh <- SessionTimeoutEvent{
			Device: device,
			Type:   SessionTimeoutMaxRetries,
			Error:  maxRetriesErr,
		}:
			// 送信成功
			slog.Info("デバイスタイムアウト通知を送信", "device", device.Specifier(), "totalDuration", totalDuration)
		default:
			// チャンネルがブロックされている場合は無視
			slog.Warn("タイムアウト通知チャンネルがブロックされています", "device", device.Specifier())
		}
	} else {
		slog.Warn("タイムアウト通知チャンネルが設定されていません", "device", device.Specifier())
	}
	return maxRetriesErr
}

func (s *Session) CreateSetPropertyMessage(device echonet_lite.IPAndEOJ, properties echonet_lite.Properties) *echonet_lite.ECHONETLiteMessage {
	return &echonet_lite.ECHONETLiteMessage{
		TID:        s.newTID(),
		SEOJ:       s.eoj,
		DEOJ:       device.EOJ,
		ESV:        echonet_lite.ESVSetC,
		Properties: properties,
	}
}

// コールバックを登録解除する関数
func (s *Session) UnregisterCallback(key Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.dispatchTable, key)
}

// registerCallbackForResponse は応答受信用のコールバックを登録する
func (s *Session) registerCallbackForResponse(
	ctx context.Context,
	key Key,
	responseESVs []echonet_lite.ESVType,
	responseCh chan<- *echonet_lite.ECHONETLiteMessage,
) {
	s.registerCallback(key, responseESVs, func(ip net.IP, respMsg *echonet_lite.ECHONETLiteMessage) (CallbackCompleteStatus, error) {
		// 応答メッセージをチャネルに送信
		select {
		case <-ctx.Done():
			// コンテキストがキャンセルされた場合は何もしない
		default:
			responseCh <- respMsg
		}

		// 必ず登録解除する（ブロードキャストを想定しない）
		s.UnregisterCallback(key)

		return CallbackFinished, nil
	})
}

// deviceResponse はブロードキャスト時の各デバイスの応答状態を管理する
type deviceResponse struct {
	device     echonet_lite.IPAndEOJ
	responseCh chan *echonet_lite.ECHONETLiteMessage
	responded  bool
	response   *echonet_lite.ECHONETLiteMessage
}

// BroadcastResult はブロードキャストの結果を表す
type BroadcastResult struct {
	Device   echonet_lite.IPAndEOJ
	Response *echonet_lite.ECHONETLiteMessage
	Error    error
	// NewlyFailedEPCs は、応答はあったが取得を拒否された EPC のうち、今回新たに失敗したもの
	NewlyFailedEPCs []echonet_lite.EPCType
}

// waitForResponseWithRetry は送信後の応答待ちと再送処理を行う
// 注意: 最初の送信は呼び出し側で行うこと
func (s *Session) waitForResponseWithRetry(
	ctx context.Context,
	device echonet_lite.IPAndEOJ,
	msg *echonet_lite.ECHONETLiteMessage,
	responseCh <-chan *echonet_lite.ECHONETLiteMessage,
	policy retryPolicy,
) (*echonet_lite.ECHONETLiteMessage, error) {
	if policy.fixedInterval > 0 {
		return s.waitForResponseWithFixedRetry(ctx, device, msg, responseCh, policy)
	}

	// 再送カウンタと時間追跡
	retryCount := 0
	startTime := policy.start
	if startTime.IsZero() {
		startTime = time.Now()
	}
	lastRetryTime := startTime // 最後のリトライ試行時刻（INFによるリセット判定用）

	// 初回のタイマーをジッタ付きで作成
	intervalWithJitter := s.calculateRetryIntervalWithJitter(0)
	timer := time.NewTimer(intervalWithJitter)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			// 親コンテキストがキャンセルされた場合
			return nil, ctx.Err()

		case respMsg := <-responseCh:
			if retryCount > 0 {
				slog.Info("リトライ後に完了", "device", device, "retryCount", retryCount)
			}
			// 応答を受信した場合
			return respMsg, nil

		case <-timer.C:
			// タイムアウトした場合
			now := time.Now()

			// INFメッセージによる生存確認をチェック
			// 最後のリトライ以降にデバイスからINFを受信していればリトライカウントをリセット
			lastAlive := s.getLastAliveTime(device)
			if !lastAlive.IsZero() && lastAlive.After(lastRetryTime) {
				slog.Info("INF受信によりリトライカウントをリセット", "device", device, "retryCount", retryCount, "lastAlive", lastAlive)
				retryCount = 0
			} else {
				retryCount++
			}
			lastRetryTime = now

			if retryCount >= s.MaxRetries {
				// 最大再送回数に達した場合
				return nil, s.notifyDeviceTimeout(device, startTime)
			}

			// 次の再送間隔をジッタ付きで計算 (retryCountをパラメータとして渡す)
			nextInterval := s.calculateRetryIntervalWithJitter(retryCount)

			// ログ出力（ジッタ付き間隔も表示）
			slog.Info("リクエストを再送します", "device", device, "retry", retryCount+1, "maxRetries", s.MaxRetries, "nextInterval", nextInterval)

			// 再送（送信エラーは応答なしと同じに扱い、最大回数まで続ける。
			// ここで打ち切るとタイムアウト通知に至らず、デバイスがオフラインにならない (#1036)）
			_ = s.sendMessage(device.IP, msg)

			// タイマーをジッタ付き間隔でリセット
			timer.Reset(nextInterval)
		}
	}
}

// waitForResponseWithFixedRetry は固定間隔で再送し、期限で諦める（ユーザー操作の SET 用）。
// 期限切れはネットワーク瞬断でも起こりうるので、デバイスのオフライン判定（TimeoutCh）には通知しない。
// オフライン判定は定期ポーリング側に任せる。
func (s *Session) waitForResponseWithFixedRetry(
	ctx context.Context,
	device echonet_lite.IPAndEOJ,
	msg *echonet_lite.ECHONETLiteMessage,
	responseCh <-chan *echonet_lite.ECHONETLiteMessage,
	policy retryPolicy,
) (*echonet_lite.ECHONETLiteMessage, error) {
	startTime := policy.start
	if startTime.IsZero() {
		startTime = time.Now()
	}
	attempts := 1 // 初回送信は呼び出し側で済んでいる

	// 次に再送するまでの待ち時間（期限を越えないように切り詰める）
	nextWait := func() time.Duration {
		remaining := policy.deadline - time.Since(startTime)
		return max(min(s.fixedIntervalWithJitter(policy.fixedInterval), remaining), 0)
	}

	timer := time.NewTimer(nextWait())
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()

		case respMsg := <-responseCh:
			if attempts > 1 {
				slog.Info("リトライ後に完了", "device", device, "attempts", attempts, "elapsed", time.Since(startTime))
			}
			return respMsg, nil

		case <-timer.C:
			if time.Since(startTime) >= policy.deadline {
				err := ErrSetDeadlineExceeded{Device: device, Deadline: policy.deadline, Attempts: attempts}
				slog.Warn("SET の期限切れ", "device", device, "deadline", policy.deadline, "attempts", attempts)
				return nil, err
			}

			attempts++
			wait := nextWait()
			slog.Info("リクエストを再送します", "device", device, "attempt", attempts, "deadline", policy.deadline, "nextInterval", wait)
			// 送信エラーも瞬断の一部でありうるので、期限までは再送を続ける
			_ = s.sendMessage(device.IP, msg)
			timer.Reset(wait)
		}
	}
}

// collectBroadcastResults は各デバイスの応答結果を収集する
func (s *Session) collectBroadcastResults(deviceResponses []*deviceResponse) []BroadcastResult {
	results := make([]BroadcastResult, len(deviceResponses))
	for i, dr := range deviceResponses {
		result := BroadcastResult{
			Device: dr.device,
		}
		if dr.responded {
			result.Response = dr.response
		} else {
			result.Error = fmt.Errorf("no response received")
		}
		results[i] = result
	}
	return results
}

// 共通処理を行う内部関数
func (s *Session) sendRequestWithContext(
	ctx context.Context,
	device echonet_lite.IPAndEOJ,
	msg *echonet_lite.ECHONETLiteMessage,
	policy retryPolicy,
) (*echonet_lite.ECHONETLiteMessage, error) {
	// 結果を受け取るためのチャネル
	responseCh := make(chan *echonet_lite.ECHONETLiteMessage, 1)

	// キーを取得
	key := MakeKey(msg)

	// コールバックを登録
	s.registerCallbackForResponse(ctx, key, msg.ESV.ResponseESVs(), responseCh)

	// 関数終了時にコールバックを登録解除するための遅延処理
	defer func() {
		// レスポンスチャネルがコールバック内で既に登録解除される可能性があるが、
		// 念のため再度呼び出す（重複しても問題ない）
		s.UnregisterCallback(key)
	}()

	// 最初のリクエスト送信（期限は送信前から数える。送信がブロックしても期限が延びないように）
	policy.start = time.Now()
	// 送信エラーは応答なしと同じに扱い、再送の経路に任せる
	_ = s.sendMessage(device.IP, msg)

	// 応答待ちと再送処理
	return s.waitForResponseWithRetry(ctx, device, msg, responseCh, policy)
}

// sendRequestWithContextBroadcast は同一クラスコードの複数デバイスへブロードキャストリクエストを送信する
func (s *Session) sendRequestWithContextBroadcast(
	ctx context.Context,
	devices []echonet_lite.IPAndEOJ,
	msg *echonet_lite.ECHONETLiteMessage,
) ([]BroadcastResult, error) {
	if len(devices) == 0 {
		return nil, fmt.Errorf("devices list is empty")
	}

	// 全デバイスが同一IPとclassCodeを持つことを確認
	firstDevice := devices[0]
	for _, d := range devices[1:] {
		if !d.IP.Equal(firstDevice.IP) || d.EOJ.ClassCode() != firstDevice.EOJ.ClassCode() {
			return nil, fmt.Errorf("all devices must have same IP and classCode")
		}
	}

	// ブロードキャスト用メッセージを作成（instanceCode = 0）
	broadcastMsg := &echonet_lite.ECHONETLiteMessage{
		TID:              msg.TID,
		SEOJ:             msg.SEOJ,
		DEOJ:             echonet_lite.MakeEOJ(msg.DEOJ.ClassCode(), 0),
		ESV:              msg.ESV,
		Properties:       msg.Properties,
		SetGetProperties: msg.SetGetProperties,
	}

	// 各デバイス用の応答管理構造体を準備
	deviceResponses := make([]*deviceResponse, len(devices))
	deviceMap := make(map[echonet_lite.EOJ]*deviceResponse)
	for i, device := range devices {
		dr := &deviceResponse{
			device:     device,
			responseCh: make(chan *echonet_lite.ECHONETLiteMessage, 1),
			responded:  false,
		}
		deviceResponses[i] = dr
		deviceMap[device.EOJ] = dr
	}

	// TIDに対して1つのコールバックを登録（複数デバイスからの応答を各chanに分配）
	key := MakeKey(broadcastMsg)
	s.registerCallback(key, msg.ESV.ResponseESVs(), func(ip net.IP, respMsg *echonet_lite.ECHONETLiteMessage) (CallbackCompleteStatus, error) {
		// 応答したデバイスを特定し、対応するchanに送信
		if dr, ok := deviceMap[respMsg.SEOJ]; ok {
			select {
			case dr.responseCh <- respMsg:
				// 応答をチャネルに送信
			default:
				// チャネルがフルまたは既に閉じられている場合は無視
			}
		}
		return CallbackContinue, nil
	})

	// ブロードキャストメッセージを送信（送信エラーは応答なしと同じに扱い、各インスタンスの再送に任せる。
	// ここで打ち切ると、どのインスタンスもタイムアウト通知に至らずオフラインにならない (#1036)）
	startedAt := time.Now()
	_ = s.sendMessage(devices[0].IP, broadcastMsg)

	// 各インスタンス用にgoroutineでwaitForResponseWithRetryを実行
	var wg sync.WaitGroup
	for i, dr := range deviceResponses {
		wg.Add(1)
		go func(index int, deviceResp *deviceResponse) {
			defer wg.Done()

			// 各デバイス用のメッセージを作成
			deviceMsg := &echonet_lite.ECHONETLiteMessage{
				TID:              msg.TID,
				SEOJ:             msg.SEOJ,
				DEOJ:             deviceResp.device.EOJ,
				ESV:              msg.ESV,
				Properties:       msg.Properties,
				SetGetProperties: msg.SetGetProperties,
			}

			// 各デバイス用の応答待ち（最初の送信は既に完了）
			respMsg, err := s.waitForResponseWithRetry(ctx, deviceResp.device, deviceMsg, deviceResp.responseCh, retryPolicy{start: startedAt})
			if err == nil {
				deviceResp.responded = true
				deviceResp.response = respMsg
			}
		}(i, dr)
	}

	// 全goroutineの完了を待つ
	wg.Wait()

	// 全goroutineが完了した後にクリーンアップ
	s.UnregisterCallback(key)
	for _, dr := range deviceResponses {
		close(dr.responseCh)
	}

	// 結果を収集
	return s.collectBroadcastResults(deviceResponses), nil
}

// GetPropertiesBroadcast - 同一クラスコードの複数デバイスからブロードキャストでプロパティ取得
func (s *Session) GetPropertiesBroadcast(
	ctx context.Context,
	devices []echonet_lite.IPAndEOJ,
	EPCs []echonet_lite.EPCType,
) ([]BroadcastResult, error) {
	if len(devices) == 0 {
		return nil, fmt.Errorf("devices list is empty")
	}

	// メッセージを作成（最初のデバイスをベースにする）
	msg := s.CreateGetPropertyMessage(devices[0], EPCs)

	// ブロードキャスト送信
	results, err := s.sendRequestWithContextBroadcast(ctx, devices, msg)
	if err != nil {
		return nil, err
	}

	// 各デバイスの結果を処理
	for i := range results {
		result := &results[i]
		if result.Response != nil {
			// 共通処理を使用
			success, successProperties, failedEPCs := s.processGetPropertiesResponse(result.Device, result.Response)
			result.NewlyFailedEPCs = failedEPCs

			// 結果が空の場合はエラーとして扱う
			if !success && len(successProperties) == 0 {
				result.Error = fmt.Errorf("no properties retrieved successfully")
			}
		}
	}

	return results, nil
}

// processGetPropertiesResponse は Get プロパティの応答を共通処理する
func (s *Session) processGetPropertiesResponse(device echonet_lite.IPAndEOJ, respMsg *echonet_lite.ECHONETLiteMessage) (bool, echonet_lite.Properties, []echonet_lite.EPCType) {
	// 応答を処理
	success := respMsg.ESV == echonet_lite.ESVGet_Res

	// 成功/失敗のプロパティを分類
	successProperties := make(echonet_lite.Properties, 0, len(respMsg.Properties))
	failedEPCs := make([]echonet_lite.EPCType, 0, len(respMsg.Properties))

	for _, p := range respMsg.Properties {
		if p.EDT != nil {
			successProperties = append(successProperties, p)
		} else {
			failedEPCs = append(failedEPCs, p.EPC)
		}
	}

	failedEPCs = s.updateFailedEPCs(device, successProperties, failedEPCs)

	return success, successProperties, failedEPCs
}

func (s *Session) updateFailedEPCs(device echonet_lite.IPAndEOJ, success echonet_lite.Properties, failed []echonet_lite.EPCType) []echonet_lite.EPCType {
	key := device.Key()

	s.mu.Lock()
	defer s.mu.Unlock()

	// 既存の失敗リストを取得 (存在しない場合は空のスライス)
	existingFailedEPCs := make([]echonet_lite.EPCType, 0)
	if f, ok := s.failedEPCs[key]; ok {
		existingFailedEPCs = append(existingFailedEPCs, f...) // コピーを作成
	}

	// 1. 今回成功したEPCを既存の失敗リストから削除する
	if len(success) > 0 {
		remainingFailedEPCs := make([]echonet_lite.EPCType, 0, len(existingFailedEPCs))
		successEPCs := make(map[echonet_lite.EPCType]struct{}, len(success))
		for _, p := range success {
			successEPCs[p.EPC] = struct{}{}
		}
		for _, epc := range existingFailedEPCs {
			if _, found := successEPCs[epc]; !found {
				remainingFailedEPCs = append(remainingFailedEPCs, epc)
			}
		}
		existingFailedEPCs = remainingFailedEPCs // 更新
	}

	// 2. 今回失敗したEPCのうち、まだ記録されていないものを追加し、戻り値リストを作成する
	newlyFailedForReturn := make([]echonet_lite.EPCType, 0, len(failed))
	if len(failed) > 0 {
		currentFailedSet := make(map[echonet_lite.EPCType]struct{}, len(existingFailedEPCs))
		for _, epc := range existingFailedEPCs {
			currentFailedSet[epc] = struct{}{}
		}

		for _, epc := range failed {
			if _, found := currentFailedSet[epc]; !found {
				// まだ記録されていない失敗
				existingFailedEPCs = append(existingFailedEPCs, epc)     // 内部状態に追加
				newlyFailedForReturn = append(newlyFailedForReturn, epc) // 戻り値リストに追加
				currentFailedSet[epc] = struct{}{}                       // Setにも追加して重複を防ぐ
			}
		}
	}

	// 3. 更新された失敗リストをマップに保存（空なら削除）
	if len(existingFailedEPCs) == 0 {
		delete(s.failedEPCs, key)
	} else {
		s.failedEPCs[key] = existingFailedEPCs
	}

	return newlyFailedForReturn // 今回新たに失敗として記録されたEPCのみを返す
}

// GetProperties - プロパティ取得
func (s *Session) GetProperties(
	ctx context.Context,
	device echonet_lite.IPAndEOJ,
	EPCs []echonet_lite.EPCType,
) (bool, echonet_lite.Properties, []echonet_lite.EPCType, error) {
	// メッセージを作成
	msg := s.CreateGetPropertyMessage(device, EPCs)

	// 共通処理を呼び出し（指数バックオフ）
	respMsg, err := s.sendRequestWithContext(ctx, device, msg, retryPolicy{})

	// エラーチェック
	if err != nil {
		// タイムアウトやコンテキストキャンセルの場合
		return false, nil, EPCs, err
	}

	// 共通処理を使用
	success, successProperties, failedEPCs := s.processGetPropertiesResponse(device, respMsg)

	return success, successProperties, failedEPCs, nil
}

// SetProperties - プロパティ設定
// 同じ機器・同じプロパティ・同じ値の SET が進行中なら、新たに送らずその結果を待って返す
// （押し直しや複数クライアントからの同じ操作で、同じ SET が並行して再送されるのを防ぐ）
func (s *Session) SetProperties(
	ctx context.Context,
	device echonet_lite.IPAndEOJ,
	properties echonet_lite.Properties,
) (bool, echonet_lite.Properties, []echonet_lite.EPCType, error) {
	key := inflightSetKey(device, properties)

	s.mu.Lock()
	if s.inflightSets == nil {
		s.inflightSets = make(map[string]*inflightSet)
	}
	if existing, ok := s.inflightSets[key]; ok {
		existing.waiters++
		s.mu.Unlock()
		slog.Info("進行中の同じ SET に相乗りします", "device", device)
		select {
		case <-existing.done:
			return existing.success, slices.Clone(existing.successProperties), slices.Clone(existing.failedEPCs), existing.err
		case <-ctx.Done():
			return false, nil, epcsOf(properties), ctx.Err()
		}
	}
	call := &inflightSet{done: make(chan struct{})}
	s.inflightSets[key] = call
	s.mu.Unlock()

	call.success, call.successProperties, call.failedEPCs, call.err = s.setPropertiesOnce(ctx, device, properties)

	// 登録の削除と完了通知を同じロック内で行い、その間に同じ SET が別に始まる隙間をなくす
	s.mu.Lock()
	delete(s.inflightSets, key)
	close(call.done)
	s.mu.Unlock()

	return call.success, slices.Clone(call.successProperties), slices.Clone(call.failedEPCs), call.err
}

// inflightSetKey は SET の相乗り判定用キー（機器 + EPC/EDT の並び）を作る
func inflightSetKey(device echonet_lite.IPAndEOJ, properties echonet_lite.Properties) string {
	// WebSocket の要求はマップから作られ順序が一定しないので、EPC 順に並べて比較する
	sorted := slices.Clone(properties)
	slices.SortStableFunc(sorted, func(a, b echonet_lite.Property) int { return int(a.EPC) - int(b.EPC) })
	var b strings.Builder
	b.WriteString(device.Key())
	for _, p := range sorted {
		fmt.Fprintf(&b, "|%02X=%X", byte(p.EPC), p.EDT)
	}
	return b.String()
}

func epcsOf(properties echonet_lite.Properties) []echonet_lite.EPCType {
	epcs := make([]echonet_lite.EPCType, 0, len(properties))
	for _, p := range properties {
		epcs = append(epcs, p.EPC)
	}
	return epcs
}

// setPropertiesOnce は SET を 1 件送り、固定間隔の再送で期限まで応答を待つ
func (s *Session) setPropertiesOnce(
	ctx context.Context,
	device echonet_lite.IPAndEOJ,
	properties echonet_lite.Properties,
) (bool, echonet_lite.Properties, []echonet_lite.EPCType, error) {
	// メッセージを作成
	msg := s.CreateSetPropertyMessage(device, properties)

	policy := retryPolicy{fixedInterval: s.SetRetryInterval, deadline: s.SetRetryDeadline}
	if policy.fixedInterval <= 0 {
		policy.fixedInterval = DefaultSetRetryInterval
	}
	if policy.deadline <= 0 {
		policy.deadline = DefaultSetRetryDeadline
	}

	// 共通処理を呼び出し
	respMsg, err := s.sendRequestWithContext(ctx, device, msg, policy)

	// エラーチェック
	if err != nil {
		// タイムアウトやコンテキストキャンセルの場合
		return false, nil, epcsOf(properties), err
	}

	// 応答を処理
	success := respMsg.ESV == echonet_lite.ESVSet_Res

	// 成功/失敗のプロパティを分類
	successProperties := make(echonet_lite.Properties, 0, len(properties))
	failedEPCs := make([]echonet_lite.EPCType, 0, len(properties))

	// Setは EDT == nil が成功
	for i, p := range respMsg.Properties {
		if p.EDT == nil {
			successProperties = append(successProperties, properties[i])
		} else {
			failedEPCs = append(failedEPCs, p.EPC)
		}
	}

	return success, successProperties, failedEPCs, nil
}
