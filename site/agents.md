# Try Instantia locally

Find an input that breaks a claim, let another operator replay it and keep the failure as a regression test.

- Source: https://github.com/WillBeebe/instantia
- Collection: https://catena.fyi (Catena, infrastructure for verifiable multi-agent cooperation)

## Get Instantia

Use Git and Go 1.26 or newer on macOS or Linux. The first build downloads the pinned public modules.

```sh
git clone https://github.com/WillBeebe/instantia.git
cd instantia
go build -o bin/instantia ./cmd/instantia
```

## Run the demo

The compiled demo needs no model, server or network connection. The fixed suite finds four failures in eight cases, then zero in the corrected revision.

```sh
bin/instantia demo
```

## Explore from a seed

Start from a lunchtime input that passes. The search tests date boundaries and tries smaller inputs, up to 41 unique probes.

```sh
bin/instantia explore -revision before -seed '2024-03-01T12:30:00+01:00'
```

## Limits

Keep evidence local by default and retain the trusted claim digest independently. A successful run covers only the cases tried.
