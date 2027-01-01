package echonet_lite

const Humidifier_ClassCode EOJClassCode = 0x0139

func (PropertyRegistry) Humidifier() PropertyTable {
	return PropertyTable{ClassCode: Humidifier_ClassCode, Description: "Humidifier", DescriptionTranslations: map[string]string{"ja": "加湿器"},
		EPCDesc: map[EPCType]PropertyDesc{
			0xb4: {Name: "Measured relative humidity", NameTranslations: map[string]string{"ja": "相対湿度計測値"}, Decoder: NumberDesc{Min: 0, Max: 100, Unit: "%"}},
			// Local gateway extension: preserve native modes that C1 cannot represent.
			0xf0: {Name: "SwitchBot mode", NameTranslations: map[string]string{"ja": "SwitchBot 運転モード"},
				Aliases:           map[string][]byte{"level4": {1}, "level3": {2}, "level2": {3}, "level1": {4}, "humidity": {5}, "sleep": {6}, "autoMode": {7}, "drying": {8}},
				AliasTranslations: map[string]map[string]string{"ja": {"level4": "レベル4", "level3": "レベル3", "level2": "レベル2", "level1": "レベル1", "humidity": "湿度指定", "sleep": "おやすみ", "autoMode": "自動", "drying": "乾燥"}}},
			0xc1: {Name: "Humidification level", NameTranslations: map[string]string{"ja": "加湿設定（強さ）"},
				Aliases:           map[string][]byte{"low": {0x31}, "medium": {0x32}, "high": {0x33}, "auto": {0x70}},
				AliasTranslations: map[string]map[string]string{"ja": {"low": "弱", "medium": "中", "high": "強", "auto": "自動"}}},
		}}
}
