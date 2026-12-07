// The protocol's endpoints as C++ calls. docs/protocol.md describes them;
// internal/client is the Go equivalent.
#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "crossaver/http.hpp"
#include "crossaver/manifest.hpp"
#include "crossaver/result.hpp"

namespace crossaver {

inline constexpr int kProtocolVersion = 1;

namespace action {
inline constexpr char kNone[] = "none";
inline constexpr char kPush[] = "push";
inline constexpr char kPull[] = "pull";
inline constexpr char kConflict[] = "conflict";
inline constexpr char kWait[] = "wait";
inline constexpr char kUnbound[] = "unbound";
}  // namespace action

namespace errcode {
inline constexpr char kMissingBlobs[] = "missing_blobs";
inline constexpr char kRetry[] = "retry";
inline constexpr char kUnauthorized[] = "unauthorized";
}  // namespace errcode

struct ServerInfo {
    std::string version;
    int protocol = 0;
};

struct PairStart {
    std::string code;  // shown to the user, e.g. "K7QM-4XPR"
    std::string poll_secret;
    int expires_in = 0;
    int interval = 5;
    std::string link_url;  // the panel page that approves this code; empty from older servers

    // link_page is link_url without the code: the short address to show
    // next to the code, for people who'd rather type the code than a URL.
    std::string link_page() const { return link_url.substr(0, link_url.find('?')); }
};

struct PairPoll {
    bool approved = false;
    std::string token;
};

struct Profile {
    std::string id;
    std::string label;
};

struct ProfileState {
    std::string id;
    bool bound = false;
    std::string player;
};

struct Snapshot {
    int64_t id = 0;
    std::string content_hash;
    std::string game_version;
    int64_t created_at = 0;
    Manifest manifest;  // only in a pull plan
};

struct SyncRequest {
    std::string game;
    std::string title;
    std::string profile;
    std::string game_version;
    Manifest manifest;
};

struct SyncPlan {
    std::string action;
    int64_t line = 0;
    std::vector<std::string> missing;
    bool has_snapshot = false;
    Snapshot snapshot;
};

struct CommitResult {
    std::string action;
    int64_t snapshot = 0;
};

struct LineInfo {
    std::string game;
    std::string title;
    bool has_head = false;
    Snapshot head;
};

class Client {
public:
    Client(Transport& transport, std::string token) : t_(transport), token_(std::move(token)) {}

    Result<ServerInfo> info();
    Result<PairStart> start_pair(const std::string& name, const std::string& kind);
    Result<PairPoll> poll_pair(const std::string& poll_secret);

    Result<std::vector<ProfileState>> profiles(const std::vector<Profile>& profiles);
    Result<SyncPlan> sync(const SyncRequest& req);
    // On missing_blobs the error's code says so; missing_out gets the list.
    Result<CommitResult> commit(const SyncRequest& req, std::vector<std::string>* missing_out = nullptr);
    Status ack(const std::string& profile, int64_t line, int64_t snapshot, const std::string& content_hash);
    Result<std::vector<LineInfo>> lines(const std::string& profile);

    Status put_blob(const std::string& hash, Reader& body, uint64_t size);
    // Streams the blob into sink. The caller verifies the bytes.
    Status get_blob(const std::string& hash, Writer& sink);

private:
    Result<json::Value> call(const std::string& method, const std::string& path, const json::Value* body,
                             std::vector<std::string>* missing_out = nullptr);
    HttpRequest request(const std::string& method, const std::string& path) const;
    static Error http_error(const HttpResponse& resp, std::vector<std::string>* missing_out);

    Transport& t_;
    std::string token_;
};

}  // namespace crossaver
