# Roadmap

What isn't done yet. What is done is described in the other pages.

## Consoles

- **Switch: first hardware test.** The app builds and its engine is
  tested on a PC; the checklist is in
  [switch-app.md](switch-app.md#testing-on-a-console).
- **Switch: a QR code on the link screen**, so linking is a scan instead
  of typing. The server side is done (`link_url`); the app needs a
  pixel-level screen instead of the text console.
- **Wii U: first hardware test**, and HTTPS once the plugin has a source
  of randomness ([wiiu-plugin.md](wiiu-plugin.md#https)).
- **Later:** a Switch sysmodule that syncs when a game exits.

## Android

- A first release with the APK on the downloads page.
- More real-world mileage on phones and handhelds
  ([android-app.md](android-app.md)).

## Hosted service

The public instance runs at https://crossaver.bulgaaw.com with sign-ups
closed. Before they open:

- an email provider for sign-in emails;
- per-account storage limits;
- a privacy policy and terms;
- S3-compatible storage, once local disk isn't enough.

## Desktop

- A first run of the macOS package on a Mac.
- Notifications on Windows (they work on Linux and macOS).
- Code signing, if there's ever a budget for it.

## Panel and API

- Unzip and hash uploads in the browser, so only changed files are sent.
- Webhooks (`snapshot.created`, `conflict.opened`) and OAuth apps for
  the public API.
