package models

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jiaming2012/slack-trading/src/go/models"
)

// Baseline benchmark for the simulation hot path, independent of Postgres,
// Twirp and Python. It measures what one Playground.Tick costs in process and
// what one playground holds on the heap for a year of 1-minute bars.
//
// Run:
//   go test -run 'TestPlaygroundHeap' -v ./src/go/backtester/models/
//   go test -run XXX -bench 'BenchmarkTick' -benchmem ./src/go/backtester/models/

const (
	benchMinutesPerDay = 390
	benchTradingDays   = 252
	benchYearCandles   = benchMinutesPerDay * benchTradingDays // 98,280
)

func benchCandles(n int, start time.Time) []*models.PolygonAggregateBarV2 {
	out := make([]*models.PolygonAggregateBarV2, 0, n)
	px := 200.0
	for i := range n {
		// small deterministic walk so fills/equity move
		px += float64((i%7)-3) * 0.05
		out = append(out, &models.PolygonAggregateBarV2{
			Timestamp: start.Add(time.Duration(i) * time.Minute),
			Open:      px,
			High:      px + 0.1,
			Low:       px - 0.1,
			Close:     px,
			Volume:    1000,
		})
	}
	return out
}

func benchPlayground(tb testing.TB, nCandles int, nOptionSyms int) *Playground {
	tb.Helper()
	tz, err := time.LoadLocation("America/New_York")
	if err != nil {
		tb.Fatal(err)
	}
	start := time.Date(2025, time.January, 2, 9, 30, 0, 0, tz)
	end := start.Add(time.Duration(nCandles+10) * time.Minute)
	source := models.CandleRepositorySource{Type: "bench"}

	repos := []*CandleRepository{}
	stockRepo, err := NewCandleRepository(models.StockSymbol("AAPL"), time.Minute, benchCandles(nCandles, start), []string{}, nil, 0, source)
	if err != nil {
		tb.Fatal(err)
	}
	repos = append(repos, stockRepo)

	brokerData := make(map[models.OptionSymbol][]*models.AggregateBarWithIndicators)
	for k := range nOptionSyms {
		sym := models.OptionSymbol(fmt.Sprintf("AAPL250620C00%03d000", 200+k*5))
		cs := benchCandles(nCandles, start)
		repo, err := NewCandleRepository(sym, time.Minute, cs, []string{}, nil, 0, source)
		if err != nil {
			tb.Fatal(err)
		}
		repos = append(repos, repo)
		bars := make([]*models.AggregateBarWithIndicators, len(cs))
		for i, c := range cs {
			bars[i] = &models.AggregateBarWithIndicators{Timestamp: c.Timestamp, Open: c.Open, High: c.High, Low: c.Low, Close: c.Close}
		}
		brokerData[sym] = bars
	}

	pg, err := NewPlayground(PlaygroundConfig{
		Balance: 100_000,
		Clock:   NewClock(start, end, nil),
		Mode:    ModeSimulation,
		Now:     start,
		Feeds:   repos,
	})
	if err != nil {
		tb.Fatal(err)
	}
	pg.OptionsBroker = &MockOptionsBroker{data: brokerData}
	return pg
}

func heapNow() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// TestPlaygroundHeap reports heap held by one playground, so creation cost is
// visible without a profiler. Not an assertion; it prints.
func TestPlaygroundHeap(t *testing.T) {
	cases := []struct {
		name    string
		candles int
		opts    int
	}{
		{"1y_1min_stock_only", benchYearCandles, 0},
		{"1y_1min_stock+4options", benchYearCandles, 4},
		{"3mo_1min_stock_only", benchYearCandles / 4, 0},
	}
	for _, c := range cases {
		before := heapNow()
		pg := benchPlayground(t, c.candles, c.opts)
		after := heapNow()
		held := after - before
		perCandle := float64(held) / float64(c.candles*(1+c.opts))
		t.Logf("%-26s candles=%7d repos=%d heap=%6.1f MB  (%.0f B/candle)", c.name, c.candles, 1+c.opts, float64(held)/1e6, perCandle)
		runtime.KeepAlive(pg)
	}
}

func benchPlaceMarket(tb testing.TB, pg *Playground, id uint, side TradierOrderSide, qty float64) {
	tb.Helper()
	order, err := NewOrderRecord(id, nil, nil, uuid.Nil, OrderRecordClassEquity, AccountRoleMock, pg.GetCurrentTime(), "AAPL", side, qty, Market, Day, 0, nil, nil, OrderRecordStatusPending, "", nil, false, nil, nil)
	if err != nil {
		tb.Fatal(err)
	}
	changes, err := pg.PlaceOrder(order)
	if err != nil {
		tb.Fatal(err)
	}
	for _, ch := range changes {
		if err := ch.Commit(); err != nil {
			tb.Fatal(err)
		}
	}
}

func runTicks(b *testing.B, pg *Playground, withOrders bool) {
	b.ReportAllocs()
	b.ResetTimer()
	var id uint = 1
	for i := 0; i < b.N; i++ {
		if withOrders && i%benchMinutesPerDay == 0 {
			b.StopTimer()
			if i%(2*benchMinutesPerDay) == 0 {
				benchPlaceMarket(b, pg, id, TradierOrderSideBuy, 10)
			} else {
				benchPlaceMarket(b, pg, id, TradierOrderSideSell, 10)
			}
			id++
			b.StartTimer()
		}
		delta, err := pg.Tick(time.Minute, false, nil)
		if err != nil {
			b.Fatal(err)
		}
		if delta.IsBacktestComplete {
			b.Fatalf("backtest complete after %d ticks; raise candle count", i)
		}
	}
}

// BenchmarkTick_Idle: no open orders or positions, stock feed only.
func BenchmarkTick_Idle(b *testing.B) {
	pg := benchPlayground(b, benchYearCandles+b.N+1, 0)
	runTicks(b, pg, false)
}

// BenchmarkTick_Positions: a market order every trading day so the fill,
// positions-cache and equity paths are exercised.
func BenchmarkTick_Positions(b *testing.B) {
	pg := benchPlayground(b, benchYearCandles+b.N+1, 0)
	runTicks(b, pg, true)
}

// BenchmarkTick_FiveFeeds: stock plus four option repositories, idle.
func BenchmarkTick_FiveFeeds(b *testing.B) {
	pg := benchPlayground(b, benchYearCandles+b.N+1, 4)
	runTicks(b, pg, false)
}
