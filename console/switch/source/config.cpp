#include "config.hpp"

#include "crossaver/folder_store.hpp"
#include "crossaver/json.hpp"

namespace {
const std::string kPath = std::string(kConfigDir) + "/switch.json";
}

Config Config::load() {
    Config c;
    auto text = crossaver::fsutil::read_file(kPath, 64 * 1024);
    if (!text.ok()) return c;
    auto v = crossaver::json::parse(*text);
    if (!v.ok()) return c;
    c.server = (*v)["server"].as_string();
    c.token = (*v)["token"].as_string();
    return c;
}

crossaver::TlsOptions tls_options() {
    crossaver::TlsOptions o;
    auto pem = crossaver::fsutil::read_file(std::string(kConfigDir) + "/ca.pem", 1024 * 1024);
    if (pem.ok()) o.extra_ca_pem = *pem;
    return o;
}

crossaver::Status Config::save() const {
    auto o = crossaver::json::Value::object();
    o.set("server", crossaver::json::Value::string(server));
    o.set("token", crossaver::json::Value::string(token));
    return crossaver::fsutil::write_file(kPath, crossaver::json::write(o) + "\n");
}
