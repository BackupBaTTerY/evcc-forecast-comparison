# Where evcc users would find the comparison

A user picks a price forecast at one moment: when setting up a merged tariff or a planner forecast. The evcc documentation explains that step on the page **Tariffs & forecasts**, and the dialog in evcc is where the choice is made. These are the two places proposed here.

Both proposals are drafts. They are written against evcc-io/docs and evcc-io/evcc as of 30 December 2026 and have not been built there.

## Proposal A: the table on the Tariffs & forecasts page

`docs.evcc.io/<lang>/tariffs`, section **Combining Tariffs** (`#merged`). Step 3 there reads: "Set up the second source as Secondary tariff, e.g. a price forecast service. The provider list shows which services are available for your country." That sentence is where the question "which one?" comes up, and today the page has no answer.

The change in evcc-io/docs:

1. Add `src/components/ForecastComparison.astro` (the file next to this one).
2. In `src/content/docs/en/_intros/_tariffs.mdx`, after the section **Combining Tariffs**, add:

   ```mdx
   import ForecastComparison from "@components/ForecastComparison.astro";

   ### Choosing a Price Forecast \{#price-forecast\}

   Several services forecast prices beyond the day-ahead auction.
   The table shows how close each one was to the published prices in your country, and what the charging window it would have picked cost extra.
   Figures that rest on fewer than 30 days are marked as preliminary.

   <ForecastComparison lang="en" />
   ```

3. Point step 3 of **Combining Tariffs** and the last bullet of **Planner Forecast** to `#price-forecast`.

What the user gets: the page already guesses the country from the time zone and remembers a changed choice (`CountryFilter.astro`, `?country=de`). The table follows that same choice, the language of the page and its light or dark theme. Nothing has to be selected twice.

What the docs take on: one component of about 60 lines and one paragraph per language. The figures are not part of the docs build. They are read from the published comparison when the page is opened, so the docs never show an old state and need no rebuild.

`site/embed-example.html` in this repository shows the mechanism with a stand-in host page.

## Proposal B: a link in the tariff dialog of evcc

**Configuration → Tariffs & forecasts → Add tariff** and **Add forecast → Add planner forecast** open `TariffModal.vue`. Under the provider select it shows a short description of the tariff type (`config.tariff.<type>.description`).

The change in evcc-io/evcc: one more sentence with a link for the types `grid` and `planner`, for example "Price forecasts compared for your country", pointing to `https://docs.evcc.io/<lang>/tariffs?country=<country>#price-forecast`. The docs page already understands `?country=`.

What the user gets: the comparison is one click away at the moment a provider is chosen, also for users who never open the documentation.

What evcc takes on: one translated string and one link. No data, no request to another server from the evcc installation.

## Recommendation

A first, B once A exists. A needs changes in the documentation only and can be judged on a preview build. B is small, but it only makes sense when its target is there.
