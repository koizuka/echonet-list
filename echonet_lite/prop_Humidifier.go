package echonet_lite

const Humidifier_ClassCode EOJClassCode = 0x0139

func (PropertyRegistry) Humidifier() PropertyTable {
	return PropertyTable{ClassCode: Humidifier_ClassCode, Description: "Humidifier", DescriptionTranslations: map[string]string{"ja": "加湿器"},
		EPCDesc: map[EPCType]PropertyDesc{
			0xb4: {Name: "Measured relative humidity", NameTranslations: map[string]string{"ja": "相対湿度計測値"}, Decoder: NumberDesc{Min: 0, Max: 100, Unit: "%"}},
			0xc0: {Name: "Target humidity", NameTranslations: map[string]string{"ja": "目標湿度"}, Decoder: NumberDesc{Min: 0, Max: 100, Unit: "%"},
				Aliases: map[string][]byte{"auto": {0x70}, "continuous": {0x71}, "intermittent": {0x72}}, AliasTranslations: map[string]map[string]string{"ja": {"auto": "自動", "continuous": "連続", "intermittent": "間欠"}}},
			0xc5: {Name: "Tank water level", NameTranslations: map[string]string{"ja": "タンク水量"},
				Aliases: map[string][]byte{"empty": {0x40}, "low": {0x41}, "mediumLow": {0x42}, "medium": {0x43}, "mediumHigh": {0x44}, "high": {0x45}}, AliasTranslations: map[string]map[string]string{"ja": {"empty": "空", "low": "少", "mediumLow": "やや少", "medium": "中", "mediumHigh": "やや多", "high": "多"}}},
			// Local gateway extension: preserve native modes that C1 cannot represent.
			0xf0: {Name: "SwitchBot mode", NameTranslations: map[string]string{"ja": "SwitchBot 運転モード"},
				Aliases:           map[string][]byte{"level4": {1}, "level3": {2}, "level2": {3}, "level1": {4}, "humidity": {5}, "sleep": {6}, "autoMode": {7}, "drying": {8}},
				AliasTranslations: map[string]map[string]string{"ja": {"level4": "強", "level3": "中", "level2": "弱", "level1": "静か", "humidity": "おまかせ", "sleep": "おやすみ", "autoMode": "のど・肌", "drying": "乾燥"}}},
			0xc1: {Name: "Humidification level", NameTranslations: map[string]string{"ja": "加湿設定（強さ）"},
				Aliases:           map[string][]byte{"low": {0x31}, "medium": {0x32}, "high": {0x33}, "auto": {0x70}},
				AliasTranslations: map[string]map[string]string{"ja": {"low": "弱", "medium": "中", "high": "強", "auto": "自動"}}},
		}}
}
