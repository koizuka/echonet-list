package server

import (
	"context"
	"echonet-list/config"
	"echonet-list/echonet_lite/handler"
	"echonet-list/echonet_lite/network"
	"echonet-list/internal/switchbot"
	"fmt"
	"os"
	"path/filepath"
)

type Server struct {
	stopMeters  func()
	ctx         context.Context
	liteHandler *handler.ECHONETLiteHandler
}

func NewServer(ctx context.Context, cfg *config.Config) (*Server, error) {
	debug := false
	if cfg != nil {
		debug = cfg.Debug
	}

	// ハンドラーオプションを作成
	options := handler.ECHONETLieHandlerOptions{Debug: debug}

	// データファイルパス設定を追加
	if cfg != nil {
		options.DevicesFile = cfg.DataFiles.DevicesFile
		options.AliasesFile = cfg.DataFiles.AliasesFile
		options.GroupsFile = cfg.DataFiles.GroupsFile
	}

	// 履歴設定を追加
	if cfg != nil {
		options.HistoryOptions = handler.HistoryOptions{
			PerDeviceSettableLimit:    cfg.History.PerDeviceSettableLimit,
			PerDeviceNonSettableLimit: cfg.History.PerDeviceNonSettableLimit,
			HistoryFilePath:           cfg.DataFiles.HistoryFile,
		}
	}

	// ネットワーク監視設定を追加
	if cfg != nil && cfg.Network.MonitorEnabled {
		options.NetworkMonitorConfig = &network.NetworkMonitorConfig{
			Enabled: cfg.Network.MonitorEnabled,
		}
	}

	var humidifiers map[byte]handler.Humidifier
	var humidifierBLE switchbot.Meters
	var controls map[byte]*switchbot.Blind
	var catalog switchbot.Catalog
	var syncNames bool
	if cfg != nil {
		var err error
		humidifiers, err = configuredHumidifiers(cfg.SwitchBot.Humidifiers)
		if err != nil {
			return nil, err
		}
		addresses := make(map[string]int, len(cfg.SwitchBot.Humidifiers))
		for id, c := range cfg.SwitchBot.Humidifiers {
			addresses[id] = c.Instance
		}
		humidifierBLE, err = switchbot.NewMeters(addresses)
		if err != nil {
			return nil, err
		}
		syncNames = cfg.SwitchBot.Sync
		path := ""
		if syncNames || len(cfg.SwitchBot.BlindControls) > 0 {
			path = catalogFile
		}
		catalog, err = switchbot.LoadCatalog(path, cfg.SwitchBot.Meters)
		if err == nil {
			err = validateMeterAddresses(catalog, humidifierBLE)
		}
		if err == nil && len(cfg.SwitchBot.BlindControls) > 0 {
			dir := os.Getenv("CREDENTIALS_DIRECTORY")
			if dir == "" {
				return nil, fmt.Errorf("SwitchBot blinds require a systemd credential")
			}
			controls, err = catalog.Controls(filepath.Join(dir, "switchbot.toml"), cfg.SwitchBot.BlindControls)
		}
		if err != nil {
			return nil, err
		}
	}
	// ECHONETLiteHandlerの作成
	liteHandler, err := handler.NewECHONETLiteHandler(ctx, options)
	if err != nil {
		return nil, err
	}

	// メインループの開始
	if len(humidifiers) > 0 {
		liteHandler.ConfigureHumidifiers(humidifiers)
	}
	for n, b := range controls {
		liteHandler.GetDataManagementHandler().ConfigureBlind(n, b.SetPosition)
	}
	liteHandler.StartMainLoop()

	// 通知を監視するゴルーチン
	// SubscribeNotifications を使用して専用チャンネルを取得
	serverNotificationCh := liteHandler.GetCore().SubscribeNotifications(100)
	go func() {
		for notification := range serverNotificationCh {
			device := liteHandler.DeviceStringWithAlias(notification.Device)

			switch notification.Type {
			case handler.DeviceAdded:
				fmt.Printf("新しいデバイスが検出されました: %v\n", device)
			case handler.DeviceOffline:
				fmt.Printf("デバイス %v がオフラインになりました\n", device)
			case handler.DeviceOnline:
				fmt.Printf("デバイス %v がオンラインに復旧しました\n", device)
			case handler.DeviceTimeout:
				// fmt.Printf("デバイス %v へのリクエストがタイムアウトしました: %v\n",
				// 	device, notification.Error)
			}
		}
	}()

	// ノードリストの通知
	_ = liteHandler.NotifyNodeList()

	// 起動時に　discover をするが、時間がかかるので goroutineで実行する
	go func() {
		_ = liteHandler.Discover()
	}()

	var stop func()
	if len(catalog) > 0 || syncNames || len(humidifierBLE) > 0 {
		stop = startCatalog(ctx, catalog, syncNames, humidifierBLE, liteHandler.GetDataManagementHandler())
	}
	if len(humidifiers) > 0 {
		pollCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); liteHandler.GetDataManagementHandler().PollHumidifiers(pollCtx) }()
		stopBLE := stop
		stop = func() {
			cancel()
			<-done
			if stopBLE != nil {
				stopBLE()
			}
		}
	}
	return &Server{
		stopMeters:  stop,
		ctx:         ctx,
		liteHandler: liteHandler,
	}, nil
}

func (s *Server) Close() error {
	if s.stopMeters != nil {
		s.stopMeters()
	}
	return s.liteHandler.Close()
}

func (s *Server) GetHandler() *handler.ECHONETLiteHandler {
	return s.liteHandler
}
