package views

// View models are pre-formatted by the ops package (present.go). Views render
// strings; the ops package owns formatting, health classification, and scope
// logic — so templ components stay purely presentational.

// InitialState is the JSON island the Alpine `ops` component boots from
// (deep-link reproduction: URL scope → server → island → Alpine state).
type InitialState struct {
	Symbols    []string `json:"symbols"`
	Strategies []string `json:"strategies"`
	Window     string   `json:"window"`
	Sort       string   `json:"sort"`
}

// PageData is everything the full-page render needs; fragments reuse the
// per-panel slices.
type PageData struct {
	Initial       InitialState
	SymbolsCSV    string
	StrategiesCSV string
	Window        string
	Sort          string
	Infra         InfraVM
	KPIs          KPIRowVM
	Fleet         FleetVM
	Orders        OrdersVM
	Signals       SignalsVM
	Candles       CandlesVM
	Events        EventsVM
}

type InfraVM struct {
	Uptime        string // e.g. "3d 14h 22m"
	Datasource    string // e.g. "polygon"
	DatasourceAge string // e.g. "2s ago"
	IngestPerMin  string // e.g. "7.2"
}

type KPIVM struct {
	Label string
	Value string
	Sub   string
	Class string // text color class for the value (worst-state rule, etc.)
}

type KPIRowVM struct {
	Cards []KPIVM
}

type ChipVM struct {
	Value string
	On    bool
}

type FleetRowVM struct {
	ClientID      string
	Strategy      string
	Type          string
	Symbols       []string
	DotClass      string // e.g. "dot ok dot-ok"
	Heartbeat     string // e.g. "8s ago"
	HbClass       string // heartbeat cell color class
	CandlesPerMin string
	Open          string
	Filled        string
	Signals       string
	Rejects       string
	RejectsHot    bool
	Selected      bool
}

type FleetVM struct {
	Rows       []FleetRowVM
	ShowingOf  string // e.g. "showing 3 of 4"
	Symbols    []ChipVM
	Strategies []ChipVM
	Sort       string // hb | name | flow
	Active     bool   // any filter applied → clear control visible
}

// ChartPoint matches Lightweight Charts' setData shape (unix seconds).
type ChartPoint struct {
	Time  int64 `json:"time"`
	Value int   `json:"value"`
}

// ChartData is the JSON data island for the placed-vs-filled chart.
type ChartData struct {
	Placed []ChartPoint `json:"placed"`
	Filled []ChartPoint `json:"filled"`
}

type OrdersVM struct {
	PlacedTotal string
	FilledTotal string
	Chart       ChartData
}

type SignalBarVM struct {
	Label      string
	Count      string
	WidthStyle string // e.g. "width:62%"
	ColorClass string // per-type bar color class
}

type SignalsVM struct {
	Window        string
	Rejected      string
	RejectedClass string
	Bars          []SignalBarVM
}

type CandleRowVM struct {
	Symbol string
	Period string
	Points string // SVG polyline points, precomputed in Go
	PerMin string
	Total  string
}

type CandlesVM struct {
	Rows []CandleRowVM
}

type EventRowVM struct {
	Time       string
	Badge      string // filled | placed | rejected
	BadgeClass string
	Instrument string
	Side       string
	SideClass  string
	Qty        string
	Price      string
	ClientID   string
}

type EventsVM struct {
	Rows []EventRowVM
}

// windowOptions and sortOptions drive the segmented controls.
var windowOptions = []string{"15m", "1h", "4h", "today"}

type sortOption struct {
	Key   string
	Label string
}

var sortOptions = []sortOption{
	{Key: "hb", Label: "heartbeat"},
	{Key: "name", Label: "name"},
	{Key: "flow", Label: "activity"},
}
