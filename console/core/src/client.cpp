#include "crossaver/client.hpp"

namespace crossaver {
namespace {

json::Value str(const std::string& s) { return json::Value::string(s); }

Result<Snapshot> parse_snapshot(const json::Value& v) {
    Snapshot s;
    s.id = v["id"].as_int();
    s.content_hash = v["content_hash"].as_string();
    s.game_version = v["game_version"].as_string();
    s.created_at = v["created_at"].as_int();
    if (s.id <= 0 || !is_hash(s.content_hash)) return fail("client: server sent a malformed snapshot");
    if (v.has("manifest")) {
        auto m = Manifest::from_json(v["manifest"]);
        if (!m.ok()) return m.error();
        s.manifest = std::move(*m);
    }
    return s;
}

json::Value sync_body(const SyncRequest& req) {
    json::Value o = json::Value::object();
    o.set("game", str(req.game));
    if (!req.title.empty()) o.set("title", str(req.title));
    o.set("profile", str(req.profile));
    if (!req.game_version.empty()) o.set("game_version", str(req.game_version));
    o.set("manifest", req.manifest.to_json());
    return o;
}

}  // namespace

HttpRequest Client::request(const std::string& method, const std::string& path) const {
    HttpRequest r;
    r.method = method;
    r.path = path;
    r.headers.emplace_back("X-Crossaver-Protocol", std::to_string(kProtocolVersion));
    r.headers.emplace_back("User-Agent", "crossaver-console");
    if (!token_.empty()) r.headers.emplace_back("Authorization", "Bearer " + token_);
    return r;
}

Error Client::http_error(const HttpResponse& resp, std::vector<std::string>* missing_out) {
    Error e;
    e.http_status = resp.status;
    auto body = json::parse(resp.body);
    if (body.ok() && body->has("code")) {
        e.code = (*body)["code"].as_string();
        e.message = "server: " + (*body)["message"].as_string();
        if (missing_out) {
            missing_out->clear();
            for (const auto& h : (*body)["missing"].items()) missing_out->push_back(h.as_string());
        }
    } else {
        e.message = "server: HTTP " + std::to_string(resp.status);
    }
    return e;
}

Result<json::Value> Client::call(const std::string& method, const std::string& path, const json::Value* body,
                                 std::vector<std::string>* missing_out) {
    HttpRequest req = request(method, path);
    if (body) {
        req.body = json::write(*body);
        req.headers.emplace_back("Content-Type", "application/json");
    }
    auto resp = t_.send(req, nullptr);
    if (!resp.ok()) return resp.error();
    if (resp->status < 200 || resp->status >= 300) return http_error(*resp, missing_out);
    if (resp->body.empty()) return json::Value();
    return json::parse(resp->body);
}

Result<ServerInfo> Client::info() {
    auto v = call("GET", "/api/v1/info", nullptr);
    if (!v.ok()) return v.error();
    ServerInfo i{(*v)["version"].as_string(), int((*v)["protocol"].as_int())};
    if (i.protocol != kProtocolVersion)
        return fail("server speaks protocol " + std::to_string(i.protocol) + ", this build speaks " +
                    std::to_string(kProtocolVersion));
    return i;
}

Result<PairStart> Client::start_pair(const std::string& name, const std::string& kind) {
    json::Value body = json::Value::object();
    body.set("name", str(name));
    body.set("kind", str(kind));
    auto v = call("POST", "/api/v1/pair", &body);
    if (!v.ok()) return v.error();
    PairStart p{(*v)["code"].as_string(), (*v)["poll_secret"].as_string(), int((*v)["expires_in"].as_int()),
                int((*v)["interval"].as_int(5)), (*v)["link_url"].as_string()};
    if (p.code.empty() || p.poll_secret.empty()) return fail("client: server sent an empty pairing code");
    if (p.interval < 1) p.interval = 1;
    return p;
}

Result<PairPoll> Client::poll_pair(const std::string& poll_secret) {
    json::Value body = json::Value::object();
    body.set("poll_secret", str(poll_secret));
    auto v = call("POST", "/api/v1/pair/poll", &body);
    if (!v.ok()) return v.error();
    PairPoll p;
    p.approved = (*v)["status"].as_string() == "approved";
    p.token = (*v)["token"].as_string();
    if (p.approved && p.token.empty()) return fail("client: approved without a token");
    return p;
}

Result<std::vector<ProfileState>> Client::profiles(const std::vector<Profile>& profiles) {
    json::Value list = json::Value::array();
    for (const auto& p : profiles) {
        json::Value o = json::Value::object();
        o.set("id", str(p.id));
        if (!p.label.empty()) o.set("label", str(p.label));
        list.push(std::move(o));
    }
    json::Value body = json::Value::object();
    body.set("profiles", std::move(list));
    auto v = call("PUT", "/api/v1/profiles", &body);
    if (!v.ok()) return v.error();
    std::vector<ProfileState> out;
    for (const auto& p : (*v)["profiles"].items())
        out.push_back(ProfileState{p["id"].as_string(), p["bound"].as_bool(), p["player"].as_string()});
    return out;
}

Result<SyncPlan> Client::sync(const SyncRequest& req) {
    json::Value body = sync_body(req);
    auto v = call("POST", "/api/v1/sync", &body);
    if (!v.ok()) return v.error();
    SyncPlan plan;
    plan.action = (*v)["action"].as_string();
    plan.line = (*v)["line"].as_int();
    for (const auto& h : (*v)["missing"].items()) {
        if (!is_hash(h.as_string())) return fail("client: server asked for a malformed hash");
        plan.missing.push_back(h.as_string());
    }
    if (v->has("snapshot") && !(*v)["snapshot"].is_null()) {
        auto s = parse_snapshot((*v)["snapshot"]);
        if (!s.ok()) return s.error();
        plan.has_snapshot = true;
        plan.snapshot = std::move(*s);
    }
    return plan;
}

Result<CommitResult> Client::commit(const SyncRequest& req, std::vector<std::string>* missing_out) {
    json::Value body = sync_body(req);
    auto v = call("POST", "/api/v1/commit", &body, missing_out);
    if (!v.ok()) return v.error();
    CommitResult r;
    r.action = (*v)["action"].as_string();
    r.snapshot = (*v)["snapshot"]["id"].as_int();
    return r;
}

Status Client::ack(const std::string& profile, int64_t line, int64_t snapshot, const std::string& content_hash) {
    json::Value body = json::Value::object();
    body.set("profile", str(profile));
    body.set("line", json::Value::integer(line));
    body.set("snapshot", json::Value::integer(snapshot));
    body.set("content_hash", str(content_hash));
    auto v = call("POST", "/api/v1/ack", &body);
    if (!v.ok()) return v.error();
    return ok();
}

Result<std::vector<LineInfo>> Client::lines(const std::string& profile) {
    // Profile ids are hex, a platform prefix and ':', all safe in a query.
    for (char c : profile) {
        bool safe = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == ':' ||
                    c == '-' || c == '_' || c == '.';
        if (!safe) return fail("client: profile id needs escaping: " + profile);
    }
    auto v = call("GET", "/api/v1/lines?profile=" + profile, nullptr);
    if (!v.ok()) return v.error();
    std::vector<LineInfo> out;
    for (const auto& l : (*v)["lines"].items()) {
        LineInfo info;
        info.game = l["game"].as_string();
        info.title = l["title"].as_string();
        if (l.has("head") && !l["head"].is_null()) {
            auto s = parse_snapshot(l["head"]);
            if (!s.ok()) return s.error();
            info.has_head = true;
            info.head = std::move(*s);
        }
        out.push_back(std::move(info));
    }
    return out;
}

Status Client::put_blob(const std::string& hash, Reader& body, uint64_t size) {
    HttpRequest req = request("PUT", "/api/v1/blobs/" + hash);
    req.headers.emplace_back("Content-Type", "application/octet-stream");
    req.body_stream = &body;
    req.body_size = size;
    auto resp = t_.send(req, nullptr);
    if (!resp.ok()) return resp.error();
    if (resp->status < 200 || resp->status >= 300) return http_error(*resp, nullptr);
    return ok();
}

Status Client::get_blob(const std::string& hash, Writer& sink) {
    HttpRequest req = request("GET", "/api/v1/blobs/" + hash);
    auto resp = t_.send(req, &sink);
    if (!resp.ok()) return resp.error();
    if (resp->status < 200 || resp->status >= 300) return http_error(*resp, nullptr);
    return ok();
}

}  // namespace crossaver
