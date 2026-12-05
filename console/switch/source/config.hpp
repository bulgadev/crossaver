// The app's settings on the SD card: sdmc:/config/transaver/switch.json.
#pragma once

#include <string>

#include "transaver/result.hpp"

struct Config {
    std::string server;  // "http://192.168.1.20:8420"
    std::string token;   // "tsv_..."

    bool paired() const { return !server.empty() && !token.empty(); }

    static Config load();
    transaver::Status save() const;
};

inline constexpr char kConfigDir[] = "sdmc:/config/transaver";
