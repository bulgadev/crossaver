// The app's settings on the SD card: sdmc:/config/crossaver/switch.json.
#pragma once

#include <string>

#include "crossaver/http.hpp"
#include "crossaver/result.hpp"

struct Config {
    std::string server;  // "http://192.168.1.20:8420"
    std::string token;   // "cxd_..."

    bool paired() const { return !server.empty() && !token.empty(); }

    static Config load();
    crossaver::Status save() const;
};

inline constexpr char kConfigDir[] = "sdmc:/config/crossaver";

// What HTTPS trusts besides the built-in authorities: ca.pem in the
// config folder, for a server with a private certificate authority.
crossaver::TlsOptions tls_options();
