---
title: LAN playback and HTTPS
description: Play on phones and tablets on your network, with key and tempo over HTTPS.
sidebar:
  order: 7
---

Phones and tablets on the same network play from encore-server at `http://<this-computer's-ip>:8080`. Over plain HTTP the browser allows no `AudioWorklet`, so they play with a simpler engine: stems and their sliders work, but key and tempo are off and say why. The mic for [scoring](/guides/library/#scoring) needs a secure connection too, and so does keeping the screen on while a song plays.

To get them there, serve HTTPS with a certificate those devices trust, made with [mkcert](https://github.com/FiloSottile/mkcert):

```bash
brew install mkcert
mkcert -install                                   # a local certificate authority
mkcert -cert-file lan.pem -key-file lan-key.pem 192.168.1.20 "$(scutil --get LocalHostName).local" localhost
./apps/server/bin/encore-server -tls-cert lan.pem -tls-key lan-key.pem
```

Use this computer's LAN address in place of `192.168.1.20`. Then copy `rootCA.pem` from `mkcert -CAROOT` to each device and trust it, and open `https://192.168.1.20:8080`.

:::note[iOS]
Install the profile, then turn it on in **Settings > General > About > Certificate Trust Settings**.
:::
