package echonet_lite

const Blind_ClassCode EOJClassCode = 0x0260

func (PropertyRegistry) Blind() PropertyTable {
	return PropertyTable{ClassCode: Blind_ClassCode, Description: "Electric blind or shade", DescriptionTranslations: map[string]string{"ja": "電動ブラインド・日よけ"},
		DefaultEPCs: []EPCType{0xf0, 0xf1, 0xf2},
		EPCDesc: map[EPCType]PropertyDesc{
			0xf0: {Name: "Tilt direction", NameTranslations: map[string]string{"ja": "羽根の向き"}, Aliases: map[string][]byte{"down": {1}, "horizontal": {2}, "up": {3}, "uncalibrated": {4}}, AliasTranslations: map[string]map[string]string{"ja": {"down": "下向き", "horizontal": "水平", "up": "上向き", "uncalibrated": "未校正"}}},
			0xf1: {Name: "Slat opening", NameTranslations: map[string]string{"ja": "開き具合"}, Decoder: NumberDesc{Min: 0, Max: 100, Unit: "%"}},
			0xf2: {Name: "Battery", NameTranslations: map[string]string{"ja": "電池残量"}, Decoder: NumberDesc{Min: 0, Max: 100, Unit: "%"}},
			0xf3: {Name: "Light level", NameTranslations: map[string]string{"ja": "明るさレベル"}, Decoder: NumberDesc{Min: 0, Max: 15}},
			0xf5: {Name: "Tilt control", NameTranslations: map[string]string{"ja": "開閉操作"}, Decoder: NumberDesc{Min: 0, Max: 100}},
			0xf4: {Name: "Motion", NameTranslations: map[string]string{"ja": "動作状態"}, Aliases: map[string][]byte{"moving": {1}, "stopped": {0}}, AliasTranslations: map[string]map[string]string{"ja": {"moving": "動作中", "stopped": "停止中"}}},
		}}
}
