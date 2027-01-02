package countries

import "time"

// Summary is a country in a list.
type Summary struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Code is a country code.
type Code string

// Details is one country, with every kind of field the generator maps.
type Details struct {
	Summary
	Capital    *string           `json:"capital"`
	Population int               `json:"population"`
	Area       float64           `json:"area,omitempty"`
	Languages  map[string]string `json:"languages"`
	Borders    []string          `json:"borders"`
	Neighbours []Summary         `json:"neighbours"`
	Updated    time.Time         `json:"updated"`
	Coords     [2]float64        `json:"coords"`
	Flag       []byte            `json:"flag"`
	Extra      any               `json:"extra"`
	Stats      struct {
		Rank int `json:"rank"`
	} `json:"stats"`
	Alpha   Code   `json:"alpha"`
	Count   int64  `json:"count,string"`
	Skipped string `json:"-"`
	hidden  string
	NoTag   bool
}
