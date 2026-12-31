# Price forecast comparison for evcc

evcc lists a growing number of services that forecast electricity prices for the days after the day-ahead auction. A user who has to pick one finds a table of countries and no way to tell which forecast is good. The only thing that can be compared today is how many days a forecast covers.

This project measures the forecasts and shows the result: pick a country and see, for each day ahead, how close every provider was to the published prices, and what a wrong charging window cost.

**The comparison: https://backupbattery.github.io/evcc-forecast-comparison/**

Disclosure: I run [energypriceforecast.eu](https://energypriceforecast.eu), one of the compared services. That is why everything here is open: the code, the rules and every reading. Anyone can recalculate the table, and anyone, the evcc maintainers included, can run a copy of their own.

## What the page shows

`site/index.html` is a static page without dependencies. Pick a country and a criterion:

| Criterion | Meaning |
|---|---|
| Average error | Mean distance between forecast and published price per hour, in ct/kWh |
| Extra cost of a 1, 3 or 6 h charging window | You charge in the hours the forecast calls cheapest on a day. What did that cost more per kWh than the hours that really were cheapest? |
| Extra cost with a free choice of day | The same, with the window chosen freely within the next 2 to 7 days. This is where a long forecast has to prove itself |
| Level | Was the forecast too high or too low on average? |
| Days delivered | Share of days with a complete forecast |

Each figure is shown per lead day, D+1 to D+7. Figures that rest on fewer than 30 days are marked as preliminary, and the page says so in a warning. The page also lists who takes part, who was asked and who declined.

Until enough days are on record, the switch **Sample** shows the layout with made-up providers.

## Where evcc users would find it

Two proposals, with a draft component for the evcc documentation, are in [docs-integration](docs-integration/README.md):

- **A:** the table on the documentation page *Tariffs & forecasts*, in the section where a user picks a price forecast. It follows the country filter, language and theme of that page.
- **B:** a link in the tariff dialog of evcc that leads to that table.

The page has an embed mode for this (`#embed=1`), `site/embed-example.html` shows it with a stand-in host page.

## How it measures

1. **Reading.** Three times a day every provider is read through its **evcc tariff template**, all in the same minute. The code calls evcc's own packages to render the template and run its source, so there is no provider specific code here and the comparison sees exactly what an evcc installation gets. A new template in evcc needs one entry in `providers.yaml`, nothing else.
2. **Scored forecast.** The last reading before 10:00 UTC. At that time no price for the next day is published. D+1 is the next day, each day from midnight to midnight Central European Time.
3. **Reference.** The published prices the providers deliver themselves, read after the auction. Where several providers deliver them, the median counts. A provider whose published prices differ from the others is flagged.
4. **Units.** ct/kWh on hourly means, without charges and taxes. A day counts only when the provider delivered all of its hours.
5. **Fair days.** By default only days on which every provider of a column delivered are used. The page can switch to all days of each provider.

The rules live in `internal/score` and are covered by tests. They are a first proposal, the cut-off time above all.

## Providers and consent

`providers.yaml` lists every evcc template with a multi-day price forecast, with its zones, whether it needs a key, and its consent:

- `granted`: the provider agreed in public. It is read, stored and scored.
- `pending`: asked or not asked yet. Listed on the page, not read.
- `declined`: listed on the page as not taking part, not read.

A provider agrees by opening an issue with the [consent form](https://github.com/BackupBaTTerY/evcc-forecast-comparison/issues/new?template=consent.yml). The issue is the public record, `providers.yaml` links to it. Consent can be withdrawn at any time.

## Keys

Some templates need a key, and some providers offer a longer forecast with a paid key. Without a key the comparison sees what an evcc user without a key sees.

A provider that wants the longer forecast compared hands a key to the maintainers, who store it as a repository secret (`FC_KEY_...`, the names are in `providers.yaml`). Secrets can be set by repository admins only and cannot be read back. Keys appear in no file and no log, error messages are cleaned before they are stored. The page marks providers that were read with a key.

## Run it

```sh
go build -o fcompare ./cmd/fcompare

./fcompare list      # providers and consent
./fcompare check     # providers.yaml against the evcc templates
./fcompare fetch     # read all providers that agreed, write data/snapshots/...
./fcompare score     # write site/data/scores.json and scores.js
./fcompare sample    # write made-up sample data
./fcompare bundle    # the page with its data as one file, site/standalone.html
```

The files in `site/data` are built, not kept in the repository. To look at the page locally, run `score` and `sample` and open `site/index.html`.

`.github/workflows/snapshot.yml` runs fetch and score three times a day, commits the readings and publishes `site` with GitHub Pages. It is triggered every 15 minutes, and `scripts/slot.sh` lets a run read the providers only if its window has no reading yet: 04:30 to 07:00 UTC, 08:30 to 09:40 UTC and 15:00 to 23:30 UTC. `.github/workflows/ci.yml` tests every change and moves the build to the current evcc once a week.

## Data formats

**Reading**, `data/snapshots/<date>/<HHMM>/<provider>.json`, times in UTC:

```json
{
  "format": 1,
  "provider": "energypriceforecast",
  "template": "energypriceforecast",
  "evcc": "v0.0.0-20261230033132-a62367c2e405",
  "run": "2026-12-30T09:33:00Z",
  "key_used": false,
  "zones": {
    "DE-LU": {
      "fetched": "2026-12-30T09:33:21Z",
      "unit": "EUR/kWh",
      "start": "2026-12-30T10:00:00Z",
      "values": [0.0931, 0.0894, null],
      "est": "01-",
      "slots": 89
    }
  }
}
```

`values` has one hourly mean per hour from `start`. `est` has one character per hour: `0` published price, `1` forecast, `-` gap.

**Result**, [`scores.json`](https://backupbattery.github.io/evcc-forecast-comparison/data/scores.json): per zone and provider, per lead day, the figures for the provider's own days (`own`) and for the days all providers share (`common`), with the number of days `n`. The page is one way to show it; the evcc documentation could read the same file.

## Limits

- The reference comes from the providers. A zone that only one provider serves has no second source for its published prices.
- A template that does not mark forecast slots (Voltcast today) can be scored, but cannot contribute published prices.
- Prices in other currencies are converted with the ratio between the provider's published prices and the euro reference.
- GitHub starts scheduled runs late, at times by hours, and drops some. The time of a reading therefore varies inside its window from day to day, for all providers alike. If no run starts between 08:30 and 09:40 UTC, the early reading counts for that day. A day without any reading before 10:00 UTC is not scored.
- The readings grow by a few hundred megabytes a year. Older readings can be thinned out once their days are scored.
