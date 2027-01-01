package server

import (
	"context"
	"echonet-list/client"
	"echonet-list/config"
	"echonet-list/echonet_lite"
	"echonet-list/echonet_lite/handler"
	"echonet-list/protocol"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Timeout constants for WebSocket server operations
const (
	// Initial state generation timeouts
	initialStateTimeout     = 30 * time.Second // Overall timeout for initial state generation
	deviceListFetchTimeout  = 10 * time.Second // Timeout for device list fetch from client
	listDevicesTimeout      = 15 * time.Second // Timeout for ListDevices operation
	cachedDeviceListTimeout = 3 * time.Second  // Timeout for cached device list fetch
	aliasListTimeout        = 5 * time.Second  // Timeout for alias list fetch
	groupListTimeout        = 5 * time.Second  // Timeout for group list fetch

	// Performance monitoring thresholds
	operationWarnThreshold  = 5 * time.Second  // Warn if operation takes longer than this
	operationErrorThreshold = 10 * time.Second // Error if operation takes longer than this

	// Monitoring intervals
	monitoringInterval   = 30 * time.Second // Interval for periodic monitoring
	counterLeakResetTime = 5 * time.Minute  // Reset leaked counters after this time

	// Heartbeat interval: how often the server pushes an application-level
	// server_heartbeat message so clients can detect a dead (zombie) connection.
	// Must be comfortably shorter than the client's staleness timeout (70s).
	serverHeartbeatInterval = 20 * time.Second

	// SET operation tracking window
	// Extended from 500ms to 1000ms based on empirical evidence (653ms delay observed in logs)
	// Monitor in production: if delays consistently exceed 1000ms, consider making this configurable
	setOperationTrackingWindow = 1000 * time.Millisecond // Window to track SET operations for duplicate INF detection
	// SET operation cleanup interval
	setOperationCleanupInterval = time.Second // Interval to clean up expired SET operation tracking entries
)

// StartOptions は WebSocketServer の起動オプションを表す
type StartOptions struct {
	// TLS証明書ファイルのパス (TLSを使用する場合)
	CertFile string
	// TLS秘密鍵ファイルのパス (TLSを使用する場合)
	KeyFile string
	// 定期的なプロパティ更新の間隔 (0以下で無効)
	PeriodicUpdateInterval time.Duration
	// 強制更新の間隔 (0以下で無効、通常30分程度)
	ForcedUpdateInterval time.Duration
	// サーバーの待ち受け完了を通知するチャネル
	Ready chan struct{}
	// HTTPサーバーの設定
	HTTPEnabled bool
	HTTPWebRoot string
	Weather     config.WeatherConfig
}

// setOperationTracker tracks a recent SET operation for duplicate detection.
// Entries are automatically cleaned up by cleanupSetOperationTracker after
// setOperationTrackingWindow (500ms) to prevent memory leaks.
type setOperationTracker struct {
	Value     handler.PropertyValue
	Timestamp time.Time
}

// WebSocketServer implements a WebSocket server for ECHONET Lite
type WebSocketServer struct {
	ctx                    context.Context
	cancel                 context.CancelFunc
	transport              WebSocketTransport
	echonetClient          client.ECHONETListClient
	handler                *handler.ECHONETLiteHandler
	notificationCh         <-chan handler.DeviceNotification // 専用通知チャンネル
	activeClients          atomic.Int32                      // Number of currently connected clients
	updateTicker           *time.Ticker                      // Ticker for periodic updates
	tickerDone             chan bool                         // Channel to stop the ticker goroutine
	monitorDone            chan bool                         // Channel to stop the monitor goroutine
	initialStateInProgress atomic.Int32                      // Counter for ongoing initial state generations
	lastUpdateTime         atomic.Int64                      // Unix timestamp of last periodic update (for monitoring)
	lastForcedUpdateTime   atomic.Int64                      // Unix timestamp of last forced update
	updateInterval         time.Duration                     // Expected update interval (for monitoring)
	forcedUpdateInterval   time.Duration                     // Forced update interval
	timeProvider           TimeProvider                      // Time provider for testability
	serverStartupTime      time.Time                         // Server startup timestamp
	deviceResolver         func(echonet_lite.IPAndEOJ) bool  // Resolves whether a device is known
	recentSetOps           map[string]setOperationTracker    // Tracks recent SET operations, key: "{IP}_{EOJ}_{EPC}"
	recentSetOpsMutex      sync.RWMutex                      // Protects recentSetOps
	cleanupDone            chan bool                         // Channel to stop the cleanup goroutine
	heartbeatDone          chan bool                         // Channel to stop the heartbeat goroutine
}

// NewWebSocketServer creates a new WebSocket server
func NewWebSocketServer(ctx context.Context, addr string, echonetClient client.ECHONETListClient, handler *handler.ECHONETLiteHandler, startupTime time.Time, historyOpts ...handler.HistoryOptions) (*WebSocketServer, error) {
	serverCtx, cancel := context.WithCancel(ctx)

	// Create the transport
	transport := NewDefaultWebSocketTransport(serverCtx, addr)

	// WebSocketServer用の通知チャンネルを取得
	notificationCh := handler.GetCore().SubscribeNotifications(100)

	// Create the WebSocket server
	ws := &WebSocketServer{
		ctx:               serverCtx,
		cancel:            cancel,
		transport:         transport,
		echonetClient:     echonetClient,
		handler:           handler,
		notificationCh:    notificationCh,
		tickerDone:        make(chan bool),     // Initialize the done channel
		monitorDone:       make(chan bool),     // Initialize the monitor done channel
		cleanupDone:       make(chan bool),     // Initialize the cleanup done channel
		heartbeatDone:     make(chan bool),     // Initialize the heartbeat done channel
		timeProvider:      &RealTimeProvider{}, // Use real time by default
		serverStartupTime: startupTime,
		recentSetOps:      make(map[string]setOperationTracker), // Initialize SET operation tracking map
	}

	ws.deviceResolver = func(device echonet_lite.IPAndEOJ) bool {
		if handler == nil {
			return false
		}
		dataHandler := handler.GetDataManagementHandler()
		if dataHandler == nil {
			return false
		}
		return dataHandler.IsKnownDevice(device)
	}

	// Set up the transport handlers
	transport.SetConnectHandler(ws.handleClientConnect)
	transport.SetMessageHandler(ws.handleClientMessage)
	transport.SetDisconnectHandler(ws.handleClientDisconnect)

	return ws, nil
}

// GetTransport returns the WebSocket transport
func (ws *WebSocketServer) GetTransport() WebSocketTransport {
	return ws.transport
}

// GetHistoryStore exposes the history store, primarily for testing and API handlers.
func (ws *WebSocketServer) GetHistoryStore() handler.DeviceHistoryStore {
	if ws.handler == nil {
		return nil
	}
	dataHandler := ws.handler.GetDataManagementHandler()
	if dataHandler == nil {
		return nil
	}
	return dataHandler.DeviceHistory
}

// recordHistory stores a history entry if the store is available.
func (ws *WebSocketServer) recordHistory(device handler.IPAndEOJ, epc echonet_lite.EPCType, value protocol.PropertyData, origin handler.HistoryOrigin) {
	historyStore := ws.GetHistoryStore()
	if historyStore == nil {
		return
	}

	// Determine if the property is settable
	// Online/offline events use EPC=0 (special marker for events, not a real property).
	// These should not be checked against the Set Property Map and are always non-settable.
	settable := false
	if epc != 0 && origin != handler.HistoryOriginOnline && origin != handler.HistoryOriginOffline {
		settable = ws.isPropertySettable(device, epc)
		slog.Debug("Property settable check",
			"device", device.Key(),
			"epc", fmt.Sprintf("0x%02X", epc),
			"settable", settable,
			"origin", origin)
	}

	entry := handler.DeviceHistoryEntry{
		Timestamp: time.Now().UTC(),
		Device:    device,
		EPC:       epc,
		Value:     value.ToHandlerPropertyValue(),
		Origin:    origin,
		Settable:  settable,
	}

	historyStore.Record(entry)
}

func (ws *WebSocketServer) recordPropertyChange(change handler.PropertyChangeNotification) {
	value := protocol.MakePropertyData(change.Device.EOJ.ClassCode(), change.Property)

	// Check if this notification is a duplicate of a recent SET operation (only if map is initialized)
	isDup := false
	if ws.recentSetOps != nil {
		trackingKey := fmt.Sprintf("%s_%s_%02X", change.Device.IP.String(), change.Device.EOJ.Specifier(), change.Property.EPC)

		ws.recentSetOpsMutex.Lock()
		tracker, exists := ws.recentSetOps[trackingKey]

		if exists {
			// Check if this notification matches the recent SET operation
			timeSinceSet := time.Since(tracker.Timestamp)
			valuesMatch := tracker.Value.Equals(value.ToHandlerPropertyValue())

			if valuesMatch && timeSinceSet <= setOperationTrackingWindow {
				// This is a duplicate confirmation INF - remove from tracking and skip recording
				isDup = true
				delete(ws.recentSetOps, trackingKey)

				if ws.handler != nil && ws.handler.IsDebug() {
					slog.Debug("Skipping duplicate INF notification (SET confirmation)",
						"device", change.Device.Specifier(),
						"epc", fmt.Sprintf("0x%02X", change.Property.EPC),
						"value", value,
						"timeSinceSet", timeSinceSet)
				}
			}
		}
		ws.recentSetOpsMutex.Unlock()
	}

	if ws.handler != nil && ws.handler.IsDebug() && !isDup {
		slog.Debug("Recording property change notification",
			"device", change.Device.Specifier(),
			"epc", fmt.Sprintf("0x%02X", change.Property.EPC),
			"value", value,
			"isDuplicate", isDup)
	}

	if !isDup {
		ws.recordHistory(change.Device, change.Property.EPC, value, handler.HistoryOriginNotification)
	}
}

func (ws *WebSocketServer) recordSetResult(device handler.IPAndEOJ, epc echonet_lite.EPCType, value protocol.PropertyData) {
	if ws.handler != nil && ws.handler.IsDebug() {
		slog.Debug("Recording Set operation",
			"device", device.Specifier(),
			"epc", fmt.Sprintf("0x%02X", epc),
			"value", value)
	}

	// Track this SET operation for duplicate detection BEFORE recording history
	// This ensures that if an INF notification arrives immediately after the SET,
	// it can be detected as a duplicate and not recorded separately.
	// Entries are cleaned up automatically after setOperationTrackingWindow (500ms).
	if ws.recentSetOps != nil {
		trackingKey := fmt.Sprintf("%s_%s_%02X", device.IP.String(), device.EOJ.Specifier(), epc)
		ws.recentSetOpsMutex.Lock()
		ws.recentSetOps[trackingKey] = setOperationTracker{
			Value:     value.ToHandlerPropertyValue(),
			Timestamp: time.Now(),
		}
		ws.recentSetOpsMutex.Unlock()

		if ws.handler != nil && ws.handler.IsDebug() {
			slog.Debug("Tracked SET operation",
				"key", trackingKey,
				"value", value)
		}
	}

	ws.recordHistory(device, epc, value, handler.HistoryOriginSet)
}

func (ws *WebSocketServer) clearHistoryForDevice(device handler.IPAndEOJ) {
	historyStore := ws.GetHistoryStore()
	if historyStore == nil {
		return
	}
	historyStore.Clear(device)
}

func (ws *WebSocketServer) isPropertySettable(device handler.IPAndEOJ, epc echonet_lite.EPCType) bool {
	if ws.handler == nil {
		return false
	}
	dataHandler := ws.handler.GetDataManagementHandler()
	if dataHandler == nil {
		return false
	}
	return dataHandler.HasEPCInPropertyMap(device, handler.SetPropertyMap, epc)
}

// periodicUpdater runs in a goroutine, triggering property updates at the configured interval
func (ws *WebSocketServer) periodicUpdater() {
	// Track whether this is an expected shutdown
	expectedShutdown := false

	// パニックからの回復と終了ログ
	defer func() {
		if r := recover(); r != nil {
			slog.Error("Panic in periodicUpdater", "error", r)
			// パニックは常に予期しない終了
			slog.Error("Periodic updater stopped unexpectedly")
		} else if !expectedShutdown {
			// パニック以外の予期しない終了のみエラーログ
			slog.Error("Periodic updater stopped unexpectedly")
		} else {
			// 正常終了
			slog.Info("Periodic updater stopped")
		}
	}()

	slog.Info("Periodic updater started", "interval", ws.updateInterval)

	for {
		select {
		case <-ws.updateTicker.C:
			// Check if initial state generation is in progress
			clientCount := ws.activeClients.Load()
			initialStateCount := ws.initialStateInProgress.Load()

			// Always update properties regardless of client connection status
			// but skip if initial state generation is in progress
			if initialStateCount == 0 {
				if ws.handler.IsDebug() {
					slog.Debug("Ticker triggered: Updating all device properties", "activeClients", clientCount, "initialStateInProgress", initialStateCount)
				}

				// 更新実行時刻を記録（実際に更新を開始する時点で記録）
				currentTime := time.Now()
				ws.lastUpdateTime.Store(currentTime.Unix())

				// Determine if this should be a forced update
				shouldForce := ws.shouldPerformForcedUpdate(currentTime)
				if shouldForce {
					ws.lastForcedUpdateTime.Store(currentTime.UnixNano())
				}

				// Run update in a separate goroutine to avoid blocking the ticker
				go func() {
					// パニックからの回復
					defer func() {
						if r := recover(); r != nil {
							slog.Error("Panic in UpdateProperties goroutine", "error", r)
							// パニック発生時は監視リセットのため再度タイムスタンプを更新
							ws.lastUpdateTime.Store(time.Now().Unix())
						}
					}()

					// Use an empty FilterCriteria to target all devices
					err := ws.handler.UpdateProperties(handler.FilterCriteria{}, shouldForce)
					if err != nil {
						// Log the error but don't stop the ticker
						if shouldForce {
							slog.Info("Error during forced property update", "err", err)
						} else {
							slog.Info("Error during periodic property update", "err", err)
						}
					} else if shouldForce {
						slog.Info("Forced property update completed successfully")
					}
				}()
			} else {
				if ws.handler.IsDebug() {
					slog.Debug("Ticker triggered: Skipping update (initial state generation in progress)", "count", initialStateCount)
				}
			}
		case <-ws.tickerDone:
			expectedShutdown = true
			ws.updateTicker.Stop()
			return
		case <-ws.ctx.Done(): // Ensure goroutine exits if server context is cancelled
			expectedShutdown = true
			ws.updateTicker.Stop()
			return
		}
	}
}

// shouldPerformForcedUpdate determines if the current update should be forced
func (ws *WebSocketServer) shouldPerformForcedUpdate(currentTime time.Time) bool {
	// If forced update interval is disabled (0 or negative), never force
	if ws.forcedUpdateInterval <= 0 {
		return false
	}

	// Get the last forced update time
	lastForcedUpdate := ws.lastForcedUpdateTime.Load()

	// If never forced before, check if enough time has passed since server startup
	if lastForcedUpdate == 0 {
		timeSinceStartup := currentTime.Sub(ws.serverStartupTime)
		return timeSinceStartup >= ws.forcedUpdateInterval
	}

	// Check if enough time has passed since the last forced update
	lastForcedTime := time.Unix(0, lastForcedUpdate)
	timeSinceLastForced := currentTime.Sub(lastForcedTime)
	return timeSinceLastForced >= ws.forcedUpdateInterval
}

// broadcastHeartbeats periodically pushes a server_heartbeat message to all
// connected clients. This guarantees inbound traffic on a healthy connection so
// clients can detect a dead (zombie) WebSocket even when no properties change.
func (ws *WebSocketServer) broadcastHeartbeats() {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("Panic in heartbeat broadcaster", "error", r)
		}
		slog.Info("Heartbeat broadcaster stopped")
	}()

	ticker := time.NewTicker(serverHeartbeatInterval)
	defer ticker.Stop()

	slog.Info("Heartbeat broadcaster started", "interval", serverHeartbeatInterval)

	for {
		select {
		case <-ticker.C:
			ws.sendHeartbeat()
		case <-ws.heartbeatDone:
			return
		case <-ws.ctx.Done():
			return
		}
	}
}

// sendHeartbeat broadcasts a single server_heartbeat to all clients. It returns
// false (and broadcasts nothing) when there are no connected clients. Split out
// from the ticker loop so it can be unit tested without waiting on the timer.
func (ws *WebSocketServer) sendHeartbeat() bool {
	// Skip when there are no clients to avoid pointless work.
	if ws.activeClients.Load() <= 0 {
		return false
	}
	payload := protocol.ServerHeartbeatPayload{
		Time: time.Now().Format(time.RFC3339),
	}
	if err := ws.broadcastMessageToClients(protocol.MessageTypeServerHeartbeat, payload); err != nil {
		if !isClientDisconnectedError(err) {
			slog.Error("Failed to broadcast heartbeat", "error", err)
		}
	}
	return true
}

// monitorUpdateInterval monitors the periodic update interval in a separate goroutine
func (ws *WebSocketServer) monitorUpdateInterval() {
	// パニックからの回復
	defer func() {
		if r := recover(); r != nil {
			slog.Error("Panic in update interval monitor", "error", r)
		}
		slog.Info("Update interval monitor stopped")
	}()

	startTime := time.Now()
	slog.Info("Update interval monitor started", "checkInterval", monitoringInterval, "graceTime", ws.updateInterval*3)

	// 監視用のティッカー
	ticker := time.NewTicker(monitoringInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// スタートアップ時の猶予期間をスキップ（期待間隔の3倍）
			if time.Since(startTime) < ws.updateInterval*3 {
				continue
			}

			// 最後の更新時刻をチェック
			lastUpdate := ws.lastUpdateTime.Load()
			if lastUpdate == 0 {
				// まだ一度も更新されていない
				continue
			}

			now := time.Now().Unix()
			elapsed := time.Duration(now-lastUpdate) * time.Second

			// 期待される間隔の2倍以上経過していたらエラー
			if elapsed > ws.updateInterval*2 {
				slog.Error("Periodic update appears to be stalled",
					"expectedInterval", ws.updateInterval,
					"actualElapsed", elapsed,
					"lastUpdate", time.Unix(lastUpdate, 0).Format(time.RFC3339),
					"activeClients", ws.activeClients.Load(),
					"initialStateInProgress", ws.initialStateInProgress.Load(),
				)
			}

			// Check for activeClients consistency
			activeCount := ws.activeClients.Load()
			actualCount := int32(len(ws.getActiveClientIDs()))
			if activeCount != actualCount {
				slog.Error("ActiveClients counter inconsistency detected",
					"reportedCount", activeCount,
					"actualCount", actualCount,
					"difference", activeCount-actualCount)

				// Auto-correct the counter if it's reasonable (small discrepancy)
				if activeCount < 0 || (activeCount >= 0 && actualCount >= 0 && abs(activeCount-actualCount) <= 5) {
					slog.Info("Auto-correcting activeClients counter",
						"oldValue", activeCount,
						"newValue", actualCount)
					ws.activeClients.Store(actualCount)
				}
			}

			// Check for initialStateInProgress counter leaks
			initialStateCount := ws.initialStateInProgress.Load()
			if initialStateCount > 0 {
				// If initial state generation is running for more than the leak reset time, it's likely stuck
				if time.Since(startTime) > counterLeakResetTime && initialStateCount > actualCount+5 {
					slog.Error("InitialStateInProgress counter appears to be leaked",
						"initialStateCount", initialStateCount,
						"activeClients", actualCount,
						"uptime", time.Since(startTime))

					// Reset the counter to prevent indefinite blocking of periodic updates
					slog.Warn("Resetting initialStateInProgress counter due to suspected leak",
						"oldValue", initialStateCount,
						"newValue", 0)
					ws.initialStateInProgress.Store(0)
				} else if initialStateCount > actualCount {
					// Warn if the count seems too high but not necessarily leaked
					slog.Warn("InitialStateInProgress count is higher than expected",
						"initialStateCount", initialStateCount,
						"activeClients", actualCount,
						"difference", initialStateCount-actualCount)
				}
			}
		case <-ws.monitorDone:
			return
		case <-ws.ctx.Done():
			return
		}
	}
}

// cleanupSetOperationTracker periodically removes expired SET operation tracking entries
func (ws *WebSocketServer) cleanupSetOperationTracker() {
	// パニックからの回復
	defer func() {
		if r := recover(); r != nil {
			slog.Error("Panic in SET operation tracker cleanup", "error", r)
		}
		slog.Info("SET operation tracker cleanup stopped")
	}()

	slog.Info("SET operation tracker cleanup started", "checkInterval", setOperationCleanupInterval)

	// クリーンアップ用のティッカー
	ticker := time.NewTicker(setOperationCleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// 期限切れのエントリを削除
			now := time.Now()
			ws.recentSetOpsMutex.Lock()
			for key, tracker := range ws.recentSetOps {
				if now.Sub(tracker.Timestamp) > setOperationTrackingWindow {
					delete(ws.recentSetOps, key)
					if ws.handler != nil && ws.handler.IsDebug() {
						slog.Debug("Removed expired SET operation tracker",
							"key", key,
							"age", now.Sub(tracker.Timestamp))
					}
				}
			}
			ws.recentSetOpsMutex.Unlock()

		case <-ws.cleanupDone:
			return
		case <-ws.ctx.Done():
			return
		}
	}
}

// handleClientConnect is called when a new client connects
func (ws *WebSocketServer) handleClientConnect(connID string) error {
	if ws.handler.IsDebug() {
		slog.Debug("New WebSocket connection established", "connID", connID)
	}

	// Increment active client count
	ws.activeClients.Add(1)
	if ws.handler.IsDebug() {
		slog.Debug("Active clients", "count", ws.activeClients.Load())
	}

	// Send initial state to the client asynchronously
	// Don't wait for completion to avoid blocking the connection handler
	if err := ws.sendInitialStateToClient(connID); err != nil {
		slog.Error("Failed to start initial state sending", "error", err, "connID", connID)
		// Don't return error here as connection should still be established
	}

	return nil
}

// handleClientMessage is called when a message is received from a client
func (ws *WebSocketServer) handleClientMessage(connID string, message []byte) error {
	if ws.handler.IsDebug() {
		slog.Debug("Received WebSocket message", "connID", connID, "message", string(message))
	}

	// Parse the message
	msg, err := protocol.ParseMessage(message)
	if err != nil {
		slog.Error("Error parsing message", "err", err, "connID", connID)
		// エラー応答を送信
		errorPayload := protocol.ErrorNotificationPayload{
			Code:    protocol.ErrorCodeInvalidRequestFormat,
			Message: fmt.Sprintf("Error parsing message: %v", err),
		}
		return ws.sendMessageToClient(connID, protocol.MessageTypeErrorNotification, errorPayload, "")
	}

	if ws.handler.IsDebug() {
		slog.Debug("Parsed message", "connID", connID, "type", msg.Type, "requestID", msg.RequestID)
	}

	handle := func(handler func(msg *protocol.Message) protocol.CommandResultPayload) error {
		result := handler(msg)
		if !result.Success && result.Error.Code == protocol.ErrorCodeChangeUnconfirmed {
			// The requester already receives this result. Avoid a duplicate broadcast to all users.
			slog.Info("Change unconfirmed", "requestID", msg.RequestID, "message", result.Error.Message)
		} else if !result.Success {
			slog.Error("Error for RequestID", "requestID", msg.RequestID, "message", result.Error.Message)
		}
		return ws.sendMessageToClient(connID, protocol.MessageTypeCommandResult, result, msg.RequestID)
	}

	// Handle the message based on its type
	switch msg.Type {
	case protocol.MessageTypeGetProperties:
		return handle(ws.handleGetPropertiesFromClient)
	case protocol.MessageTypeSetProperties:
		return handle(ws.handleSetPropertiesFromClient)
	case protocol.MessageTypeUpdateProperties:
		return handle(ws.handleUpdatePropertiesFromClient)
	case protocol.MessageTypeListDevices:
		return handle(ws.handleListDevicesFromClient)
	case protocol.MessageTypeManageAlias:
		return handle(ws.handleManageAliasFromClient)
	case protocol.MessageTypeManageGroup:
		return handle(ws.handleManageGroupFromClient)
	case protocol.MessageTypeDiscoverDevices:
		return handle(ws.handleDiscoverDevicesFromClient)
	case protocol.MessageTypeGetPropertyDescription:
		return handle(ws.handleGetPropertyDescriptionFromClient)
	case protocol.MessageTypeDeleteDevice:
		return handle(ws.handleDeleteDeviceFromClient)
	case protocol.MessageTypeDebugSetOffline:
		return handle(ws.handleDebugSetOfflineFromClient)
	case protocol.MessageTypeGetDeviceHistory:
		return handle(ws.handleGetDeviceHistoryFromClient)
	case protocol.MessageTypeGetLocationSettings:
		return handle(ws.handleGetLocationSettingsFromClient)
	case protocol.MessageTypeManageLocationAlias:
		return handle(ws.handleManageLocationAliasFromClient)
	case protocol.MessageTypeSetLocationOrder:
		return handle(ws.handleSetLocationOrderFromClient)

	default:
		slog.Error("Unknown message type", "type", msg.Type)
		// エラー応答を送信
		errorPayload := protocol.ErrorNotificationPayload{
			Code:    protocol.ErrorCodeInvalidRequestFormat,
			Message: fmt.Sprintf("Unknown message type: %s", msg.Type),
		}
		return ws.sendMessageToClient(connID, protocol.MessageTypeErrorNotification, errorPayload, msg.RequestID)
	}
}

// handleClientDisconnect is called when a client disconnects
func (ws *WebSocketServer) handleClientDisconnect(connID string) {
	if ws.handler.IsDebug() {
		slog.Debug("WebSocket connection closed", "connID", connID)
	}
	// Decrement active client count
	ws.activeClients.Add(-1)
	if ws.handler.IsDebug() {
		slog.Debug("Active clients", "count", ws.activeClients.Load())
	}
}

// Start starts the WebSocket server and optionally the periodic updater
func (ws *WebSocketServer) Start(options StartOptions) error {
	// Start listening for notifications from the ECHONET Lite handler
	go ws.listenForNotifications()

	// Start the SET operation tracker cleanup goroutine
	go ws.cleanupSetOperationTracker()

	// HTTPサーバーが有効な場合は静的ファイル配信を設定
	if options.HTTPEnabled {
		if transport, ok := ws.transport.(*DefaultWebSocketTransport); ok {
			if err := transport.SetupStaticFileServer(options.HTTPWebRoot); err != nil {
				return fmt.Errorf("failed to setup static file server: %v", err)
			}
		}
	}

	// Start the periodic updater ticker if interval is positive
	if options.PeriodicUpdateInterval > 0 {
		// 更新間隔を保存（監視用）
		ws.updateInterval = options.PeriodicUpdateInterval
		ws.forcedUpdateInterval = options.ForcedUpdateInterval
		// 初期時刻は0のまま（実際の更新が開始されるまで監視を無効にするため）

		ws.updateTicker = time.NewTicker(options.PeriodicUpdateInterval)
		go ws.periodicUpdater()
		go ws.monitorUpdateInterval() // 監視goroutineも開始

		if options.ForcedUpdateInterval > 0 {
			slog.Info("Periodic property updater and monitor enabled", "interval", options.PeriodicUpdateInterval, "forcedInterval", options.ForcedUpdateInterval)
		} else {
			slog.Info("Periodic property updater and monitor enabled", "interval", options.PeriodicUpdateInterval, "forcedInterval", "disabled")
		}
	} else {
		if ws.handler.IsDebug() {
			slog.Debug("Periodic property updater disabled.")
		}
	}

	// Start the heartbeat broadcaster so clients can detect zombie connections.
	go ws.broadcastHeartbeats()

	return ws.transport.Start(options)
}

// Stop stops the WebSocket server and the periodic updater
func (ws *WebSocketServer) Stop() error {
	// Signal the periodic updater and monitor to stop if they were started
	if ws.updateTicker != nil {
		close(ws.tickerDone)
	}
	if ws.monitorDone != nil {
		close(ws.monitorDone)
	}
	if ws.cleanupDone != nil {
		close(ws.cleanupDone)
	}
	if ws.heartbeatDone != nil {
		close(ws.heartbeatDone)
	}

	// TODO: History save is now handled by handler layer

	ws.cancel() // Cancel the server context
	return ws.transport.Stop()
}

// sendInitialStateToClient sends the initial state to a client
func (ws *WebSocketServer) sendInitialStateToClient(connID string) error {
	if ws.handler.IsDebug() {
		slog.Debug("Sending initial state to client", "connID", connID)
	}

	// Run initial state generation in a separate goroutine to avoid blocking the connection handler
	go func() {
		// Increment initial state generation counter
		ws.initialStateInProgress.Add(1)

		// Ensure counter is decremented regardless of how this function exits
		defer func() {
			ws.initialStateInProgress.Add(-1)
			if ws.handler.IsDebug() {
				slog.Debug("Initial state generation counter decremented", "connID", connID, "currentCount", ws.initialStateInProgress.Load())
			}
		}()

		// Add timeout to prevent indefinite blocking
		ctx, cancel := context.WithTimeout(ws.ctx, initialStateTimeout)
		defer cancel()

		// Use channel to signal completion or timeout
		done := make(chan error, 1)

		go func() {
			// Nested goroutine panic recovery
			defer func() {
				if r := recover(); r != nil {
					slog.Error("Panic in initial state generation goroutine", "error", r, "connID", connID)
					// Ensure we send an error to the done channel
					select {
					case done <- fmt.Errorf("panic during initial state generation: %v", r):
					default:
						// Channel might be full, but we've already logged the error
					}
				}
			}()

			if err := ws.generateAndSendInitialState(connID); err != nil {
				select {
				case done <- err:
				default:
					// Channel might be full, but we'll handle timeout in the main goroutine
					slog.Warn("Failed to send error to done channel", "error", err, "connID", connID)
				}
			} else {
				select {
				case done <- nil:
				default:
					// Channel might be full, but success case is less critical
				}
			}
		}()

		// Wait for completion or timeout
		select {
		case err := <-done:
			if err != nil {
				// Check if the error is due to client disconnect
				if isClientDisconnectedError(err) {
					slog.Debug("Client disconnected during initial state generation", "connID", connID)
					// Don't try to send error notification to disconnected client
					return
				}

				slog.Error("Failed to send initial state", "error", err, "connID", connID)

				// Send error notification to client only if still connected
				errorPayload := protocol.ErrorNotificationPayload{
					Code:    protocol.ErrorCodeInternalServerError,
					Message: "Failed to load initial state",
				}
				if sendErr := ws.sendMessageToClient(connID, protocol.MessageTypeErrorNotification, errorPayload, ""); sendErr != nil {
					if !isClientDisconnectedError(sendErr) {
						slog.Error("Failed to send error notification", "error", sendErr, "connID", connID)
					}
				}
			} else {
				if ws.handler.IsDebug() {
					slog.Debug("Initial state sent successfully", "connID", connID)
				}
			}
		case <-ctx.Done():
			slog.Error("Initial state generation timed out", "connID", connID)
			// Send timeout error to client only if still connected
			errorPayload := protocol.ErrorNotificationPayload{
				Code:    protocol.ErrorCodeInternalServerError,
				Message: "Initial state loading timed out",
			}
			if sendErr := ws.sendMessageToClient(connID, protocol.MessageTypeErrorNotification, errorPayload, ""); sendErr != nil {
				if !isClientDisconnectedError(sendErr) {
					slog.Error("Failed to send timeout notification", "error", sendErr, "connID", connID)
				}
			}
		}
	}()

	return nil
}

// abs returns the absolute value of an integer
func abs(x int32) int32 {
	if x < 0 {
		return -x
	}
	return x
}

// getActiveClientIDs returns a slice of currently connected client IDs
func (ws *WebSocketServer) getActiveClientIDs() []string {
	if transport, ok := ws.transport.(*DefaultWebSocketTransport); ok {
		transport.clientsMutex.RLock()
		defer transport.clientsMutex.RUnlock()

		clientIDs := make([]string, 0, len(transport.clients))
		for connID := range transport.clients {
			clientIDs = append(clientIDs, connID)
		}
		return clientIDs
	}
	return []string{}
}

// isClientDisconnectedError checks if the error indicates that the client has disconnected
func isClientDisconnectedError(err error) bool {
	if err == nil {
		return false
	}

	// Check for common client disconnection error patterns
	errStr := err.Error()
	return strings.Contains(errStr, "client with ID") && strings.Contains(errStr, "not found") ||
		strings.Contains(errStr, "connection reset by peer") ||
		strings.Contains(errStr, "broken pipe") ||
		strings.Contains(errStr, "use of closed network connection") ||
		strings.Contains(errStr, "failed to send message to client")
}

// getCachedDeviceList attempts to get a cached device list with minimal blocking
// This is used as a fallback when the main device list fetch times out
func (ws *WebSocketServer) getCachedDeviceList() []handler.DeviceAndProperties {
	if ws.echonetClient == nil {
		return nil
	}

	// Try to get devices with a very short timeout using a goroutine
	devicesCh := make(chan []handler.DeviceAndProperties, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Warn("Panic while getting cached device list", "error", r)
			}
		}()
		// Make another attempt - this might succeed if locks have been released
		devices := ws.echonetClient.ListDevices(handler.FilterCriteria{ExcludeOffline: false})
		select {
		case devicesCh <- devices:
		default:
			// Channel is full, discard
		}
	}()

	// Wait for cached data with short timeout
	select {
	case devices := <-devicesCh:
		return devices
	case <-time.After(cachedDeviceListTimeout):
		slog.Warn("Cached device list fetch also timed out, returning empty list")
		return []handler.DeviceAndProperties{}
	}
}

// getIDString returns the IDString used by aliases and groups for the device.
// It is empty if the NodeProfileObject's identification number is not known yet.
func (ws *WebSocketServer) getIDString(device echonet_lite.IPAndEOJ) handler.IDString {
	if ws.echonetClient == nil {
		return ""
	}
	return ws.echonetClient.GetIDString(device)
}

// toProtocolDevice converts a device and its properties to the protocol format,
// filling in its IDString, last update time and offline state.
func (ws *WebSocketServer) toProtocolDevice(device echonet_lite.IPAndEOJ, properties echonet_lite.Properties) protocol.Device {
	var isOffline bool
	if ws.handler != nil {
		isOffline = ws.handler.IsOffline(device)
	}
	result := protocol.DeviceToProtocol(
		device,
		ws.getIDString(device),
		properties,
		ws.handler.GetLastUpdateTime(device),
		isOffline,
	)
	if ws.handler != nil {
		if data := ws.handler.GetDataManagementHandler(); data != nil {
			result.BlindName = data.BlindName(device)
			result.MeterName = data.MeterName(device)
			result.IsHub2 = data.IsHub2(device)
			result.CloudName = data.CloudHumidifierName(device)
		}
	}
	return result
}

// generateAndSendInitialState generates and sends the initial state data
func (ws *WebSocketServer) generateAndSendInitialState(connID string) error {
	if ws.handler.IsDebug() {
		slog.Debug("Starting initial state generation", "connID", connID)
	}

	// Get all devices with timeout-aware fetching
	if ws.handler.IsDebug() {
		slog.Debug("Fetching device list", "connID", connID)
	}
	var devices []handler.DeviceAndProperties
	if ws.echonetClient != nil {
		// Use goroutine with timeout to fetch devices
		devicesCh := make(chan []handler.DeviceAndProperties, 1)
		errorCh := make(chan error, 1)

		// Log before starting device fetch
		fetchStartTime := time.Now()

		go func() {
			goroutineStartTime := time.Now()
			defer func() {
				if r := recover(); r != nil {
					slog.Error("Panic in device list fetch goroutine", "error", r, "connID", connID)
					select {
					case errorCh <- fmt.Errorf("panic in device list fetch: %v", r):
					default:
						// Error channel might be full, but we've logged the panic
					}
				}
			}()

			// Log when goroutine starts - only in debug mode
			if ws.handler.IsDebug() {
				slog.Debug("Device list fetch goroutine started", "connID", connID)
			}

			// Create a context for the ListDevices operation with timeout
			// Use server context to ensure proper cancellation during shutdown
			listCtx, listCancel := context.WithTimeout(ws.ctx, listDevicesTimeout)
			defer listCancel()

			// Create a channel to receive the result
			resultCh := make(chan []handler.DeviceAndProperties, 1)

			// Run ListDevices in another goroutine with context cancellation
			go func() {
				defer func() {
					if r := recover(); r != nil {
						slog.Error("Panic in ListDevices operation", "error", r, "connID", connID)
					}
				}()

				// Note: The actual ListDevices call doesn't yet support context,
				// but we can still use a timeout mechanism
				deviceList := ws.echonetClient.ListDevices(handler.FilterCriteria{ExcludeOffline: false})

				select {
				case resultCh <- deviceList:
				case <-listCtx.Done():
					// Context was cancelled, operation timed out
				}
			}()

			// Wait for either the result or timeout
			select {
			case deviceList := <-resultCh:
				goroutineDuration := time.Since(goroutineStartTime)

				// Log performance information
				if goroutineDuration > operationErrorThreshold {
					slog.Error("Device list fetch operation took too long", "connID", connID, "goroutineDuration", goroutineDuration, "deviceCount", len(deviceList))
				} else if goroutineDuration > operationWarnThreshold {
					slog.Warn("Device list fetch operation is slow", "connID", connID, "goroutineDuration", goroutineDuration, "deviceCount", len(deviceList))
				} else if ws.handler.IsDebug() {
					slog.Debug("Device list fetch operation completed", "connID", connID, "goroutineDuration", goroutineDuration, "deviceCount", len(deviceList))
				}

				select {
				case devicesCh <- deviceList:
				default:
					// Main goroutine might have timed out, but we got the result
					slog.Warn("Device list result ready but main goroutine timed out", "connID", connID)
				}

			case <-listCtx.Done():
				goroutineDuration := time.Since(goroutineStartTime)
				slog.Error("Device list fetch operation timed out", "connID", connID, "goroutineDuration", goroutineDuration)

				select {
				case errorCh <- fmt.Errorf("device list fetch timed out after %v", goroutineDuration):
				default:
					// Error channel might be full, but we've logged the error
				}
			}
		}()

		// Use a shorter timeout for device list fetching to prevent deadlocks
		// If we don't get a response within the configured timeout, fall back to cached data
		select {
		case devices = <-devicesCh:
			totalDuration := time.Since(fetchStartTime)
			// 正常時でも、呼び出し元の待機時間が長い場合は警告
			if totalDuration > operationWarnThreshold {
				slog.Warn("Device list fetch completed but took longer than expected",
					"connID", connID,
					"totalDuration", totalDuration,
					"deviceCount", len(devices))
			} else if ws.handler.IsDebug() {
				slog.Debug("Device list fetched successfully", "connID", connID, "deviceCount", len(devices), "totalDuration", totalDuration)
			}
		case err := <-errorCh:
			totalDuration := time.Since(fetchStartTime)
			slog.Error("Error during device list fetch", "connID", connID, "error", err, "totalDuration", totalDuration)
			return fmt.Errorf("error fetching device list: %w", err)
		case <-time.After(deviceListFetchTimeout):
			totalDuration := time.Since(fetchStartTime)
			slog.Warn("Device list fetch timed out, using cached data if available", "connID", connID, "totalDuration", totalDuration)
			// Try to get cached device list with minimal blocking
			devices = ws.getCachedDeviceList()
		}
	} else {
		slog.Warn("echonetClient is nil, returning empty device list", "connID", connID)
	}
	if ws.handler.IsDebug() {
		slog.Debug("Device list processing completed", "connID", connID, "deviceCount", len(devices))
	}

	// Convert devices to protocol format
	protoDevices := make(map[string]protocol.Device)
	for i, device := range devices {
		if ws.handler.IsDebug() && i < 5 { // Log first 5 devices to avoid spam
			slog.Debug("Processing device", "connID", connID, "device", device.Device.Specifier(), "index", i)
		}

		// デバイス構造体のnilチェック
		if device.Device.IP == nil {
			slog.Warn("Skipping device with nil IP", "connID", connID, "device", device.Device.Specifier())
			continue
		}

		protoDevice := ws.toProtocolDevice(device.Device, device.Properties)

		// Add to map with device identifier as key
		protoDevices[device.Device.Specifier()] = protoDevice
	}

	if ws.handler.IsDebug() {
		slog.Debug("Device conversion completed", "connID", connID, "protoDeviceCount", len(protoDevices))
	}

	// Get all aliases with timeout
	if ws.handler.IsDebug() {
		slog.Debug("Fetching alias list", "connID", connID)
	}
	aliases := make(map[string]client.IDString)
	if ws.echonetClient != nil {
		aliasCh := make(chan []client.AliasIDStringPair, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Warn("Panic while fetching alias list", "error", r, "connID", connID)
				}
			}()
			aliasList := ws.echonetClient.AliasList()
			aliasCh <- aliasList
		}()

		select {
		case aliasList := <-aliasCh:
			for _, alias := range aliasList {
				if alias.Alias != "" && alias.ID != "" {
					aliases[alias.Alias] = alias.ID
				}
			}
		case <-time.After(aliasListTimeout):
			slog.Warn("Alias list fetch timed out", "connID", connID)
			// Continue with empty aliases - this is not critical for initial state
		}
	} else {
		slog.Warn("echonetClient is nil for alias list", "connID", connID)
	}
	if ws.handler.IsDebug() {
		slog.Debug("Alias list processing completed", "connID", connID, "aliasCount", len(aliases))
	}

	// Get all groups with timeout
	if ws.handler.IsDebug() {
		slog.Debug("Fetching group list", "connID", connID)
	}
	groups := make(map[string][]client.IDString)
	if ws.echonetClient != nil {
		groupCh := make(chan []client.GroupDevicePair, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Warn("Panic while fetching group list", "error", r, "connID", connID)
				}
			}()
			groupList := ws.echonetClient.GroupList(nil)
			groupCh <- groupList
		}()

		select {
		case groupList := <-groupCh:
			for _, group := range groupList {
				if group.Group != "" {
					groups[group.Group] = group.Devices
				}
			}
		case <-time.After(groupListTimeout):
			slog.Warn("Group list fetch timed out", "connID", connID)
			// Continue with empty groups - this is not critical for initial state
		}
	} else {
		slog.Warn("echonetClient is nil for group list", "connID", connID)
	}
	if ws.handler.IsDebug() {
		slog.Debug("Group list processing completed", "connID", connID, "groupCount", len(groups))
	}

	// Get location settings
	var locationSettings *protocol.LocationSettingsData
	if locAliases, locOrder := ws.handler.GetLocationSettings(); locAliases != nil || locOrder != nil {
		locationSettings = &protocol.LocationSettingsData{
			Aliases: locAliases,
			Order:   locOrder,
		}
		if locationSettings.Aliases == nil {
			locationSettings.Aliases = make(map[string]string)
		}
		if locationSettings.Order == nil {
			locationSettings.Order = []string{}
		}
	}

	// Create initial state payload
	payload := protocol.InitialStatePayload{
		Devices:           protoDevices,
		Aliases:           aliases,
		Groups:            groups,
		LocationSettings:  locationSettings,
		ServerStartupTime: ws.serverStartupTime,
	}

	if ws.handler.IsDebug() {
		slog.Debug("Sending initial state message", "connID", connID, "totalDevices", len(protoDevices), "totalAliases", len(aliases), "totalGroups", len(groups))
	}

	// Send the message
	return ws.sendMessageToClient(connID, protocol.MessageTypeInitialState, payload, "")
}

// SuccessResponse はコマンドの成功応答を作成する
func SuccessResponse(resultJSON json.RawMessage) protocol.CommandResultPayload {
	return protocol.CommandResultPayload{
		Success: true,
		Data:    resultJSON,
	}
}

// ErrorResponse はコマンドのエラー応答を作成する
func ErrorResponse(code protocol.ErrorCode, format string, args ...any) protocol.CommandResultPayload {
	errorPayload := protocol.Error{
		Code:    code,
		Message: fmt.Sprintf(format, args...),
	}
	return protocol.CommandResultPayload{
		Success: false,
		Error:   &errorPayload,
	}
}

// sendMessageToClient sends a message to a client
func (ws *WebSocketServer) sendMessageToClient(connID string, msgType protocol.MessageType, payload interface{}, requestID string) error {
	// Create the message
	data, err := protocol.CreateMessage(msgType, payload, requestID)
	if err != nil {
		return fmt.Errorf("error creating message: %v", err)
	}

	// Send the message
	return ws.transport.SendMessage(connID, data)
}

// broadcastMessageToClients sends a message to all connected clients
func (ws *WebSocketServer) broadcastMessageToClients(msgType protocol.MessageType, payload interface{}) error {
	// Create the message
	data, err := protocol.CreateMessage(msgType, payload, "")
	if err != nil {
		slog.Error("Error creating broadcast message", "err", err)
		return err
	}

	// Send the message to all clients
	return ws.transport.BroadcastMessage(data)
}

// listenForNotifications listens for notifications from the ECHONET Lite handler
func (ws *WebSocketServer) listenForNotifications() {
	var updates <-chan struct{}
	if ws.handler != nil {
		if data := ws.handler.GetDataManagementHandler(); data != nil {
			updates = data.SensorUpdates()
		}
	}
	for {
		select {
		case <-updates:
			data := ws.handler.GetDataManagementHandler()
			meters := []protocol.Device{}
			for _, entry := range data.ListDevices(handler.FilterCriteria{}) {
				if data.BlindName(entry.Device) != "" || data.MeterName(entry.Device) != "" {
					meters = append(meters, ws.toProtocolDevice(entry.Device, entry.Properties))
				}
			}
			if err := ws.broadcastMessageToClients(protocol.MessageTypeMetersUpdated, meters); err != nil && !isClientDisconnectedError(err) {
				slog.Warn("Failed to broadcast meter catalog", "err", err)
			}
		case <-ws.ctx.Done():
			slog.Debug("Notification listener stopped")
			return
		case notification := <-ws.notificationCh:
			// Handle the notification
			switch notification.Type {
			case handler.DeviceAdded:
				slog.Info("Device added notification received", "device", notification.Device.Specifier())
				if ws.handler.IsDebug() {
					slog.Debug("Device added", "device", notification.Device.Specifier())
				}

				// Create device added payload
				device := notification.Device

				// For device_added, the device is online (not offline)
				protoDevice := protocol.DeviceToProtocol(
					device,
					ws.getIDString(device),
					echonet_lite.Properties{}, // Empty properties, will be updated later
					ws.handler.GetLastUpdateTime(device),
					false, // Device is online when added
				)

				if data := ws.handler.GetDataManagementHandler(); data != nil && (data.BlindName(device) != "" || data.MeterName(device) != "" || data.CloudHumidifierName(device) != "") {
					for _, entry := range data.ListDevices(handler.FilterCriteria{Device: handler.DeviceSpecifierFromIPAndEOJ(device)}) {
						protoDevice = ws.toProtocolDevice(device, entry.Properties)
					}
				}
				payload := protocol.DeviceAddedPayload{
					Device: protoDevice,
				}

				// Broadcast the message
				if err := ws.broadcastMessageToClients(protocol.MessageTypeDeviceAdded, payload); err != nil {
					if !isClientDisconnectedError(err) {
						slog.Error("Failed to broadcast device added message", "error", err, "device", notification.Device.Specifier())
					}
					// No logging for client disconnection errors
				} else {
					slog.Info("Device added message broadcasted", "device", notification.Device.Specifier())
				}

			case handler.DeviceRemoved:
				slog.Info("Device removed notification received", "device", notification.Device.Specifier())
				if ws.handler.IsDebug() {
					slog.Debug("Device removed", "device", notification.Device.Specifier())
				}
				ws.clearHistoryForDevice(notification.Device)

				// Create device removed payload
				device := notification.Device
				payload := protocol.DeviceDeletedPayload{
					IP:  device.IP.String(),
					EOJ: device.EOJ.Specifier(),
				}

				// Broadcast the message
				if err := ws.broadcastMessageToClients(protocol.MessageTypeDeviceDeleted, payload); err != nil {
					if !isClientDisconnectedError(err) {
						slog.Error("Failed to broadcast device deleted message", "error", err, "device", notification.Device.Specifier())
					}
					// No logging for client disconnection errors
				} else {
					slog.Info("Device deleted message broadcasted", "device", notification.Device.Specifier())
				}

			case handler.DeviceTimeout:
				slog.Error("Device timeout", "device", notification.Device.Specifier(), "error", notification.Error)

				// Create timeout notification payload
				device := notification.Device
				payload := protocol.TimeoutNotificationPayload{
					IP:      device.IP.String(),
					EOJ:     device.EOJ.Specifier(),
					Code:    protocol.ErrorCodeEchonetTimeout,
					Message: notification.Error.Error(),
				}

				// Broadcast the message
				_ = ws.broadcastMessageToClients(protocol.MessageTypeTimeoutNotification, payload)

			case handler.DeviceOffline:
				// Record offline event in history
				ws.recordHistory(notification.Device, echonet_lite.EPCType(0), protocol.PropertyData{}, handler.HistoryOriginOffline)

				// Create device offline payload
				device := notification.Device
				payload := protocol.DeviceOfflinePayload{
					IP:  device.IP.String(),
					EOJ: device.EOJ.Specifier(),
				}

				// Broadcast the message
				if err := ws.broadcastMessageToClients(protocol.MessageTypeDeviceOffline, payload); err != nil {
					if !isClientDisconnectedError(err) {
						slog.Error("Failed to broadcast device offline message", "error", err, "device", notification.Device.Specifier())
					}
					// No logging for client disconnection errors
				}

			case handler.DeviceOnline:
				// Record online event in history
				ws.recordHistory(notification.Device, echonet_lite.EPCType(0), protocol.PropertyData{}, handler.HistoryOriginOnline)

				// Create device online payload
				device := notification.Device
				payload := protocol.DeviceOnlinePayload{
					IP:  device.IP.String(),
					EOJ: device.EOJ.Specifier(),
				}

				// Broadcast the message
				if err := ws.broadcastMessageToClients(protocol.MessageTypeDeviceOnline, payload); err != nil {
					if !isClientDisconnectedError(err) {
						slog.Error("Failed to broadcast device online message", "error", err, "device", notification.Device.Specifier())
					}
					// No logging for client disconnection errors
				}
			}
		case propertyChange := <-ws.handler.PropertyChangeCh:
			// プロパティ変化通知を処理
			if ws.handler.IsDebug() {
				slog.Debug("Property changed", "device", propertyChange.Device.Specifier(), "epc", fmt.Sprintf("%02X", byte(propertyChange.Property.EPC)))
			}

			ws.recordPropertyChange(propertyChange)

			// プロパティ変化通知ペイロードを作成
			payload := protocol.PropertyChangedPayload{
				IP:    propertyChange.Device.IP.String(),
				EOJ:   propertyChange.Device.EOJ.Specifier(),
				EPC:   fmt.Sprintf("%02X", byte(propertyChange.Property.EPC)),
				Value: protocol.MakePropertyData(propertyChange.Device.EOJ.ClassCode(), propertyChange.Property),
			}

			// メッセージを非同期でブロードキャスト
			go func() {
				if err := ws.broadcastMessageToClients(protocol.MessageTypePropertyChanged, payload); err != nil {
					if !isClientDisconnectedError(err) {
						slog.Error("Failed to broadcast property change", "error", err, "device", propertyChange.Device.Specifier())
					}
					// No logging for client disconnection errors
				}
			}()
		}
	}
}
