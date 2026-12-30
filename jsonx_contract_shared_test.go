package httpdispatcher

import "encoding/json"

type dxPoint struct {
	X int     `json:"x"`
	Y float64 `json:"y,omitempty"`
}

type dxBox struct {
	Name   string            `json:"name"`
	Points []dxPoint         `json:"points"`
	Tags   map[string]string `json:"tags,omitempty"`
	Ptr    *dxPoint          `json:"ptr"`
	Raw    json.RawMessage   `json:"raw,omitempty"`
}

func dxBig() dxBox {
	b := dxBox{Name: "big"}
	for i := 0; i < 1200; i++ {
		b.Points = append(b.Points, dxPoint{X: i, Y: float64(i) / 3})
	}
	return b
}
