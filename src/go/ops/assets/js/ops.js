/* Grodt Live Ops shell script: the Alpine `ops` state component and the
 * Lightweight Charts mount hook. Loaded once from the page shell. */
(function () {
  "use strict";

  // Chart mount hook. The orders fragment carries a JSON data island and an
  // hx-preserve'd mount div: a data-only swap keeps the chart instance and
  // calls setData; a genuinely new mount creates the chart.
  var chartRef = null;
  window.opsMountOrdersChart = function () {
    var el = document.getElementById("orders-chart");
    var island = document.getElementById("orders-chart-data");
    if (!el || !island || !window.LightweightCharts) return;
    var raw = island.textContent;
    if (chartRef && chartRef.el === el && el.isConnected) {
      if (chartRef.raw !== raw) {
        var d = JSON.parse(raw);
        chartRef.placed.setData(d.placed);
        chartRef.filled.setData(d.filled);
        chartRef.raw = raw;
        chartRef.chart.timeScale().fitContent();
      }
      return;
    }
    if (chartRef) chartRef.chart.remove();
    var data = JSON.parse(raw);
    // Dark theme mapped from the handoff tokens (hex because canvas).
    var chart = LightweightCharts.createChart(el, {
      autoSize: true,
      layout: {
        background: { color: "#111623" },
        textColor: "#8b96ac",
        fontFamily: "'IBM Plex Mono', monospace",
        fontSize: 11,
        attributionLogo: false,
      },
      grid: {
        vertLines: { color: "#1a2130" },
        horzLines: { color: "#1a2130" },
      },
      rightPriceScale: { borderColor: "#1d2536" },
      timeScale: { borderColor: "#1d2536", timeVisible: true, secondsVisible: false },
      crosshair: {
        horzLine: { labelBackgroundColor: "#1a2233" },
        vertLine: { labelBackgroundColor: "#1a2233" },
      },
    });
    var seriesOpts = { lineWidth: 2, lineType: 1, priceLineVisible: false, lastValueVisible: false };
    var placed = chart.addSeries(LightweightCharts.LineSeries, Object.assign({ color: "#78bff9" }, seriesOpts));
    var filled = chart.addSeries(LightweightCharts.LineSeries, Object.assign({ color: "#52e492" }, seriesOpts));
    placed.setData(data.placed);
    filled.setData(data.filled);
    chart.timeScale().fitContent();
    chartRef = { el: el, chart: chart, placed: placed, filled: filled, raw: raw };
  };

  document.addEventListener("alpine:init", function () {
    var initEl = document.getElementById("ops-initial");
    var boot = initEl ? JSON.parse(initEl.textContent) : {};
    Alpine.data("ops", function () {
      return {
        selSymbols: boot.symbols || [],
        selStrategies: boot.strategies || [],
        window: boot.window || "1h",
        sort: boot.sort || "hb",
        clock: "",
        ago: 0,
        _refreshedAt: Date.now(),

        init: function () {
          var self = this;
          self._tick();
          setInterval(function () {
            self._tick();
          }, 1000);
          // "refreshed Ns ago" resets on any successful panel swap.
          document.body.addEventListener("htmx:afterSwap", function (e) {
            self._refreshedAt = Date.now();
            self.ago = 0;
            if (e.detail.target && e.detail.target.id === "panel-orders") {
              window.opsMountOrdersChart();
            }
          });
          // Back/forward restores the scope encoded in the URL.
          window.addEventListener("popstate", function () {
            var p = new URLSearchParams(location.search);
            self.selSymbols = p.get("symbols") ? p.get("symbols").split(",") : [];
            self.selStrategies = p.get("strategies") ? p.get("strategies").split(",") : [];
            self.window = p.get("window") || "1h";
            self.sort = p.get("sort") || "hb";
            htmx.trigger(document.body, "ops-refresh");
          });
          window.opsMountOrdersChart();
        },

        _tick: function () {
          this.ago = Math.max(0, Math.round((Date.now() - this._refreshedAt) / 1000));
          this.clock = new Date().toLocaleTimeString("en-GB", { hour12: false });
        },

        queryString: function () {
          var p = new URLSearchParams();
          if (this.selSymbols.length) p.set("symbols", this.selSymbols.join(","));
          if (this.selStrategies.length) p.set("strategies", this.selStrategies.join(","));
          p.set("window", this.window);
          p.set("sort", this.sort);
          return p.toString();
        },

        // Scope changed: reflect it in the URL (deep-link contract), then have
        // every panel re-fetch its fragment with the new params.
        refresh: function () {
          history.pushState(null, "", "/ops?" + this.queryString());
          htmx.trigger(document.body, "ops-refresh");
        },

        _toggle: function (list, v) {
          var i = list.indexOf(v);
          if (i < 0) list.push(v);
          else list.splice(i, 1);
          this.refresh();
        },
        toggleSymbol: function (s) {
          this._toggle(this.selSymbols, s);
        },
        toggleStrategy: function (s) {
          this._toggle(this.selStrategies, s);
        },
        clearFilters: function () {
          this.selSymbols = [];
          this.selStrategies = [];
          this.refresh();
        },
        setWindow: function (w) {
          this.window = w;
          this.refresh();
        },
        setSort: function (s) {
          this.sort = s;
          this.refresh();
        },
      };
    });
  });
})();
