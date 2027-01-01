package echonet_lite

const Humidifier_ClassCode EOJClassCode = 0x0139

func (PropertyRegistry) Humidifier() PropertyTable {
	return PropertyTable{ClassCode: Humidifier_ClassCode, Description: "Humidifier", DescriptionTranslations: map[string]string{"ja": "加湿器"},
		EPCDesc: map[EPCType]PropertyDesc{0xb4: {Name: "Measured relative humidity", NameTranslations: map[string]string{"ja": "相対湿度計測値"}, Decoder: NumberDesc{Min: 0, Max: 100, Unit: "%"}}}}
}
