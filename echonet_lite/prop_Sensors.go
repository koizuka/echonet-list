package echonet_lite

import (
	"encoding/binary"
	"fmt"
)

const (
	TemperatureSensor_ClassCode EOJClassCode = 0x0011
	HumiditySensor_ClassCode    EOJClassCode = 0x0012
	EPCSensorMeasurement        EPCType      = 0xe0
)

type temperatureTenths struct{}

func (temperatureTenths) ToString(edt []byte) (string, bool) {
	if len(edt) != 2 {
		return "", false
	}
	v := int16(binary.BigEndian.Uint16(edt))
	if v == -32768 || v == 32767 {
		return "", false
	}
	return fmt.Sprintf("%.1f℃", float64(v)/10), true
}

func (PropertyRegistry) TemperatureSensor() PropertyTable {
	return PropertyTable{
		ClassCode:               TemperatureSensor_ClassCode,
		Description:             "Temperature Sensor",
		DescriptionTranslations: map[string]string{"ja": "温度センサ"},
		EPCDesc: map[EPCType]PropertyDesc{
			EPCSensorMeasurement: {
				Name:             "Measured temperature",
				NameTranslations: map[string]string{"ja": "温度計測値"},
				Decoder:          temperatureTenths{},
			},
		},
	}
}

func (PropertyRegistry) HumiditySensor() PropertyTable {
	return PropertyTable{
		ClassCode:               HumiditySensor_ClassCode,
		Description:             "Humidity Sensor",
		DescriptionTranslations: map[string]string{"ja": "湿度センサ"},
		EPCDesc: map[EPCType]PropertyDesc{
			EPCSensorMeasurement: {
				Name:             "Measured relative humidity",
				NameTranslations: map[string]string{"ja": "相対湿度計測値"},
				Decoder:          NumberDesc{Min: 0, Max: 100, Unit: "%"},
			},
		},
	}
}
