# Toolchain for the Wii U plugin: devkitPPC with wut, plus the Aroma
# libraries the plugin links. Pin the tags here when cutting a release.
FROM ghcr.io/wiiu-env/devkitppc:latest

COPY --from=ghcr.io/wiiu-env/wiiupluginsystem:latest /artifacts $DEVKITPRO
COPY --from=ghcr.io/wiiu-env/libmocha:latest /artifacts $DEVKITPRO
COPY --from=ghcr.io/wiiu-env/libnotifications:latest /artifacts $DEVKITPRO

WORKDIR /src/console/wiiu
