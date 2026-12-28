# Baton, the web app

`sbx serve` serves Baton: a web app for the phones, tablets and computers
on the hub's network. It is the same code as sbx's commands underneath
(packages `hub` and `profile`), so what sbx does safely the app does the
same way.

## Running it

The hub only talks to devices on its own network, and a web page cannot
talk to the hub directly, so Baton needs a small server on a computer on
that network which stays on: a Mac, a PC or a Raspberry Pi.

```sh
sbx serve                       # serve on port 8080
sbx serve -listen :9000         # another port
sbx serve -hub 192.168.1.50     # a given hub (else pick it in Settings)
sbx serve -demo                 # a simulated hub with sample devices
```

It prints the addresses to open. In Safari on an iPhone or iPad, open one,
tap Share, then **Add to Home Screen**. On a Mac, Safari's File › Add to
Dock does the same.

To start it with the Mac, a launch agent is enough: save as
`~/Library/LaunchAgents/com.github.sofabaton.serve.plist` and run
`launchctl load` on it (with sbx's path in place of `/usr/local/bin/sbx`):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.github.sofabaton.serve</string>
  <key>ProgramArguments</key><array><string>/usr/local/bin/sbx</string><string>serve</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
```

The first time, macOS asks whether sbx may find devices on the local
network: allow it.

## On Home Assistant

The repository is also a Home Assistant app repository: the `baton` app
runs `sbx serve` on Home Assistant OS (a Green, a Yellow, a Raspberry
Pi…) and puts it in the sidebar. In Home Assistant: Settings › Apps ›
App store › ⋮ › Repositories, add `https://github.com/justinhardman303-png/sofabaton`, then install
**Baton for Sofabaton**. See [baton/DOCS.md](../baton/DOCS.md).

## What it does

- **Activities**: a tile each, to start it or, when it is on, stop it;
  and its remote: Start and Stop, every key it binds, its macros and its
  devices.
- **Devices**: each one's remote, all its commands, its macros, and
  pairing a Bluetooth device again.
- **Editing a device**: name, brand, category, icon and color; its IR
  protocol; commands (add by code, descriptor, raw data or HTTP request,
  learn from another remote, rename, reorder, delete, send to try); the
  remote's keys (press and hold), on a picture of it; power on and off; inputs; macros; and
  the whole profile as text.
- **Editing an activity**: its devices and the input each is switched to;
  its start and stop sequences (power on, power off, switch input, send a
  command, wait), step by step; keys; macros; favorites; the profile as
  text.
- **New devices** from a template, a file of IR codes (Flipper, irdb,
  SmartIR, LIRC, Girr, Pronto…), profile text, or blank; **new
  activities** with default sequences to start from.
- **Order** of devices and activities on the remote.
- **Backup** (the same file as `sbx dump`) and **restore**, with the plan
  shown first; backups kept every night and before every restore (in a
  `backups` folder beside `-config`), and a history of Baton's changes,
  each of which can be undone.
- **Now**: the activity that is on, and what a media player plays (on
  Home Assistant, with the app's `media_player` option).
- **Code search**: Flipper-IRDB's and irdb's files, by maker and model,
  to start a device from or add commands to one.
- **Sequences**: rows dragged to their place, a step tried before saving,
  steps and keys copied from another activity, an activity duplicated.

Every save shows what will change on the hub first, then sends the
change to the remote. Renaming a command or a macro renames it in the
keys, power commands, inputs and macros that use it; deleting one says
what else it removed.

## Good to know

- A hub talks to one app at a time. Baton connects when you use it and
  lets go after 2 minutes unused (`-idle`), so the Sofabaton app works
  in between; Settings › Disconnect now lets go at once.
- Baton remembers what the hub holds (the hub answers slowly), and
  refreshes it with its own changes; after changes made from the
  Sofabaton app, tap ↻.
- Start and Stop go through the hub's MQTT broker when Baton has it
  (`-mqtt mqtt://user:password@host:port`, or on Home Assistant its
  Mosquitto app's), as the remote's do (docs/protocol/mqtt.md); else they
  run the activity's start and stop sequences as the hub stores them
  (family 0x5F).
- Changes are written to X2 hubs only, as everywhere in sbx; X1 and X1S
  hubs can be viewed.
- The server has no password: anyone on the network who can open the page
  can change the hub, as with the hub itself. Do not expose its port to
  the internet.

## API

The page uses a JSON API under `/api/`, which scripts can use too:
`GET status`, `GET overview`, `GET entities/{id}/remote`, `POST
entities/{id}/press` (`{"button": "Vol+"}`, `{"command": id}` or
`{"macro": id}`), `GET|POST devices/{id}/profile|plan|apply`, `POST
devices`, `DELETE devices/{id}`, the same for `activities`, `POST order`,
`GET backup`, `POST restore[?apply=1]`, `GET|POST backups`, `GET
history`, `POST history/{id}/undo[?apply=1]`, `POST
activities/{id}/state` (`{"on": true}`), `POST activities/{id}/run`, `GET
now`, `GET now/playing`, `GET ir/search?q=`, `POST ir/fetch`. See
`webapp/server.go`.
