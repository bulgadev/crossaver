#include "config.hpp"

#include "transaver/folder_store.hpp"
#include "transaver/json.hpp"

namespace {
const std::string kPath = std::string(kConfigDir) + "/switch.json";
}

Config Config::load() {
    Config c;
    auto text = transaver::fsutil::read_file(kPath, 64 * 1024);
    if (!text.ok()) return c;
    auto v = transaver::json::parse(*text);
    if (!v.ok()) return c;
    c.server = (*v)["server"].as_string();
    c.token = (*v)["token"].as_string();
    return c;
}

transaver::TlsOptions tls_options() {
    transaver::TlsOptions o;
    auto pem = transaver::fsutil::read_file(std::string(kConfigDir) + "/ca.pem", 1024 * 1024);
    if (pem.ok()) o.extra_ca_pem = *pem;
    return o;
}

transaver::Status Config::save() const {
    auto o = transaver::json::Value::object();
    o.set("server", transaver::json::Value::string(server));
    o.set("token", transaver::json::Value::string(token));
    return transaver::fsutil::write_file(kPath, transaver::json::write(o) + "\n");
}
