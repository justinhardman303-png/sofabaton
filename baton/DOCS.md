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
- **media_player**: a media player's entity id (such as
  `media_player.theater`): the Activities page then shows what it plays,
  with its picture, beside the activity that is on.

## Starting activities as the remote does

When the hub is set up with an MQTT broker (the Sofabaton app's "HA
remote", or `sbx mqtt`) and Home Assistant runs the **Mosquitto broker**
app, Baton starts and stops activities through it, exactly as the remote
does: the hub knows which activity is on. Without a broker, Start and Stop
run the activity's start and stop sequences.

## Backups and Undo

Every change Baton saves can be undone, from the **Undo** in the "Saved"
message or from Backup › Recent changes; you see what undoing it changes
first. Baton also backs the hub up every night after 3 a.m. (keeping 14)
and before every restore, in the app's data folder; Backup › Kept backups
downloads or restores them.

Baton remembers what the hub holds, so screens open quickly. After
changing something from the Sofabaton app, tap ↻ (or Settings › Reload
from the hub).

## Notes

- The app shares the host's network: the hub connects back to it on TCP
  ports 8200-8263, and is found by UDP broadcast on 8100-8102.
- If the hub gets a new IP address from your router, Baton finds it again
  by its name.
- Changes are written to X2 hubs only; X1 and X1S hubs can be viewed.
