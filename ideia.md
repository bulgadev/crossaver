I have a bunch of ways I can play the same games. I have an switch, a wii u, a emulator, a emulator inside the switch and wii u.

Sometimes the vibe is playing on my phone, sometimes is on my computer and sometimes is on my switch, and it goes on. But then my save for that game is in another place. And when I start a game Ill have to always play on that device. The result: I end up not playing (bad ending)

WHAT IF, there was an application that synced all my saves easily. So Im playing on my phone, I save and it syncs the saves somewhere. Then on my computer I can get that save easily, and continue playing.

That brings two problems:

- How'll the consoles sync? -> We make could make a web platform with an hosted server, then specific solutions for each thing that needs it. For switch we make a payload, for an wii u we make an app, for phone we make an app too. On computer you self host a lightweight host and operate trough the web panel.
- Emulator save to native save? How? -> Honestly, no ideia. Idk how we pick up an switch emulator save on a actual switch.

Stack wise I would say templ (htmx) + go for the website and c++ for the deamons and apps. DB -> sqlite is fine.
