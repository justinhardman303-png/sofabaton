# Changelog

## 0.8.0

- Keys are set on a picture of the remote: tap a button to choose what a
  press and a hold of it do. Buttons with nothing set are outlined.
- Each step of a sequence has an icon and a color for its kind, on a line
  that joins them.
- An icon and a color are picked from pictures, and an activity's devices
  show their icons.

## 0.7.1

- In the editors a row is moved by its left edge, away from Delete on the
  right, where one was easily tapped for the other.

## 0.7.0

- A new look. Activities are lit picture tiles, each with its own scene
  and color, and the one that is on glows; Now shows what plays, with its
  artwork and progress.
- The remote looks like one: a ring with OK in the middle, volume and
  channel rockers, and color and letter keys that say what a press and a
  hold do.
- New icons, and light and dark designs; on a wide screen the tabs stand
  at the side and the remote sits beside its activity.
- An activity's tile has one button: Start, or Stop when it is on. Both
  are on its remote.

## 0.6.5

- Pages no longer wait 8 s for the activities that are on: the hub does
  not answer that over MQTT while Baton holds its connection, so Baton
  asks the hub directly after one miss.

## 0.6.4

- Faster pages with idle_seconds 0 (Baton keeps the hub): what Baton read
  is kept until its own changes, and refilled in the background, so
  views open from memory instead of waiting several seconds on the hub.

## 0.6.3

- Turning a key overlay on is quicker: the device key is pressed before
  the keys are lent, without reading every device's labels.

## 0.6.2

- Key overlays no longer sync the remote each time (it was busy for a
  while on every switch); pass `"sync": true` to sync it.

## 0.6.1

- A new command on an MQTT device (one that tells Home Assistant) needs no
  signal: its Signal is "None", and Add no longer does nothing.

## 0.6.0

- **Key overlays**: lend an activity's menu keys (arrows, OK, Back, Menu)
  to one of its devices for a while, then give them back, from Home
  Assistant or a script: `POST /api/activities/{id}/overlay` with
  `{"device": "NexiGo", "press": "Menu"}` turns it on, `DELETE` with
  `{"press": "Back"}` turns it off, `GET` says whether it is on. Only the
  short presses change, so a hold bound on those keys keeps working. What
  the keys did before is saved, so an overlay survives a restart.

## 0.5.0

- **Power sequences**: a device's Power on and Power off can be several
  steps, commands and waits, for a device that takes more than one press
  to switch on or off (a projector that asks to press Power again).
  Device › Power & inputs: + Command, + Wait, and ▷ Try to run the steps
  before saving. Activities run them as before, when they power the
  device on or off.
- A device with no power setup shows "Set up power", and one with it
  "Remove power setup".

## 0.4.2

- Keys can run something on a hold only, with nothing on a press (the
  lights on the color keys, say). Saving such a key used to fail or drop
  it. On the remote view, a tap on such a key runs its hold.
- Copy keys lists the other activity's keys by device, with a box to
  tick or clear a whole device, and can copy press and hold, the holds
  only (keeping this activity's presses), or the presses only.

## 0.4.1

- Fixed: a soundbar's inputs from the Sofabaton app's catalog (TCL
  Sound's) were still left out of the device editor, and saving the
  device would have rewritten them: the app keeps them in an input mode
  of their own, which Baton now keeps. They can be reordered or removed;
  commands cannot be added among them.
- Fixed: an activity whose sequences have waits of 0 seconds (the
  Sofabaton app writes them) could not be saved from its Text tab.

## 0.4.0

- **Undo**: every change Baton saves (edits, new and deleted devices and
  activities, the order, learned codes, restores) can be undone, from the
  "Saved" message or Backup › Recent changes, with what undoing it does
  shown first.
- **Automatic backups**: every night after 3 a.m. (the last 14 kept) and
  before every restore, listed under Backup › Kept backups to download or
  restore; and "Back up now".
- **Activities start as from the remote**: with the hub's MQTT broker
  (Home Assistant's Mosquitto app), Start and Stop go through the hub's
  own activity control, so the hub knows which activity is on.
- **Now**: the Activities page shows the activity that is on, and, with
  the new `media_player` option, what its media player plays.
- **Sequences**: drag steps (and commands, inputs, keys' lists and the
  device and activity order) to their place; ▷ tries one step, or runs a
  whole sequence, before saving; copy steps or keys from another activity;
  duplicate an activity from its More tab.
- **Find codes online**: search Flipper-IRDB and irdb by maker or model,
  to start a new device from a file or add some of its commands to a
  device (Commands › Find codes online).
- Fixed: an MQTT device (such as one the Sofabaton app made for Home
  Assistant) with inputs could not be saved.
- Fixed: inputs the Sofabaton app set up with codes of their own (a
  soundbar from its catalog) were left out of the device editor; they are
  listed, and can be reordered or removed, with commands added among them.

## 0.3.2

- The editors no longer jump to the top of the page on every change: the
  page stays where it was, and a row moved up or down stays under your
  finger, highlighted, so ▲ can be tapped again and again.
- Fixed: saving an activity rewrote its start and stop sequences even
  when they were unchanged, because the Sofabaton app stores their steps
  in a different (equivalent) layout. Steps are now compared by what
  they do, so only what you changed is written.

## 0.3.1

- Fixed: an activity with a device whose inputs the Sofabaton app stored
  with their own codes (a soundbar from its catalog, say) could not be
  saved ("has no command #0"). Such inputs now go by their names.
- Opening an activity's editor reads only that activity and its devices'
  names (it read every device's whole remote before).
- After you open Baton, it reads the whole hub into memory in the
  background, a little at a time, so editors and remotes open at once.
- What you tap goes before the remotes loading in the background.
- A page left before it loaded no longer keeps the hub busy.
- Requests that take over 2 seconds are logged, to see how slow the hub is.

## 0.3.0

- Much faster: Baton remembers what the hub said, so screens seen once
  open at once, remotes load in the background, and key presses read
  nothing first. Its own changes refresh it; ↻ reloads after changes
  made from the Sofabaton app.
- Keeps the hub's connection for 2 minutes unused (was 30 seconds), so
  presses after a pause do not wait to reconnect.

## 0.2.0

- Installs and updates download a ready-built image: nothing is compiled
  on Home Assistant.
- A hub given a new address by the router is found again by its name.
- Stops cleanly when Home Assistant stops or updates it, letting go of the
  hub; restarted by the watchdog if it stops answering.
- The status answers at once while a long save is running.

## 0.1.0

- First version: sbx serve as a Home Assistant app, in the sidebar.
