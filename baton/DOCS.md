# Baton for Sofabaton

Baton controls and configures a Sofabaton hub on your network: start and
stop activities, press any key, command or macro, and edit devices and
activities (commands, keys, power, inputs, macros, start and stop
sequences), with backups and restores. It opens from the **Sofabaton**
entry in Home Assistant's sidebar, including in the Home Assistant app on
your phone.

## First start

Open Sofabaton in the sidebar, go to **Settings**, and tap **Find hubs**
(or type the hub's IP address). Close the Sofabaton app on your phones
first: the hub talks to one app at a time and stays silent to others.

## Options

- **hub**: the hub's IP address. Optional: you can pick it in the app.
- **lan_access**: also serve the app at `http://<home assistant>:8767` to
  any device on your network, without logging in to Home Assistant, e.g.
  to add it to an iPhone's Home Screen. Off by default: Baton has no
  password of its own.
- **idle_seconds**: how long Baton keeps the hub's connection when unused
  (default 120; 0 keeps it). While it holds it, the Sofabaton app cannot
  connect.

Baton remembers what the hub holds, so screens open quickly. After
changing something from the Sofabaton app, tap ↻ (or Settings › Reload
from the hub).

## Notes

- The app shares the host's network: the hub connects back to it on TCP
  ports 8200-8263, and is found by UDP broadcast on 8100-8102.
- If the hub gets a new IP address from your router, Baton finds it again
  by its name.
- Changes are written to X2 hubs only; X1 and X1S hubs can be viewed.
