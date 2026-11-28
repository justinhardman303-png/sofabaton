# Changelog

## 0.2.0

- Installs and updates download a ready-built image: nothing is compiled
  on Home Assistant.
- A hub given a new address by the router is found again by its name.
- Stops cleanly when Home Assistant stops or updates it, letting go of the
  hub; restarted by the watchdog if it stops answering.
- The status answers at once while a long save is running.

## 0.1.0

- First version: sbx serve as a Home Assistant app, in the sidebar.
