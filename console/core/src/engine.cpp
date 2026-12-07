#include "crossaver/engine.hpp"

#include <map>
#include <vector>

#include "crossaver/sha256.hpp"

namespace crossaver {
namespace {

constexpr int kAttempts = 3;

// Passes bytes through to a save file while hashing them. close() fails if
// the bytes are not the ones the manifest promised, which aborts the whole
// restore before anything is committed.
class VerifyingWriter : public Writer {
public:
    VerifyingWriter(std::unique_ptr<Writer> inner, const Entry& want) : inner_(std::move(inner)), want_(want) {}

    Status write(const void* data, size_t n) override {
        got_ += n;
        if (got_ > want_.size) return fail("restore: " + want_.path + " is longer than expected");
        hash_.update(data, n);
        return inner_->write(data, n);
    }

    Status close() override {
        if (got_ != want_.size) return fail("restore: " + want_.path + " is shorter than expected");
        auto d = hash_.finish();
        if (to_hex(d.data(), d.size()) != want_.sha256)
            return fail("restore: " + want_.path + " does not match its hash");
        return inner_->close();
    }

private:
    std::unique_ptr<Writer> inner_;
    Entry want_;
    Sha256 hash_;
    uint64_t got_ = 0;
};

}  // namespace

Result<std::string> hash_reader(Reader& r, uint64_t* size_out) {
    Sha256 h;
    uint64_t total = 0;
    std::vector<uint8_t> buf(32768);
    for (;;) {
        auto n = r.read(buf.data(), buf.size());
        if (!n.ok()) return n.error();
        if (*n == 0) break;
        h.update(buf.data(), *n);
        total += *n;
    }
    if (size_out) *size_out = total;
    auto d = h.finish();
    return to_hex(d.data(), d.size());
}

Result<Outcome> Engine::sync(const Target& t) {
    for (int i = 0; i < kAttempts; i++) {
        auto out = once(t);
        if (!out.ok() && out.error().code == errcode::kRetry) {
            log_.info(t.game + ": line moved during sync, retrying");
            continue;
        }
        return out;
    }
    return fail(t.game + ": the save kept changing on the server; gave up for now");
}

Result<Outcome> Engine::once(const Target& t) {
    auto entries = t.save->scan();
    if (!entries.ok()) return entries.error();
    auto local = Manifest::make(std::move(*entries));
    if (!local.ok()) return local.error();

    SyncRequest req{t.game, t.title, t.profile, t.game_version, *local};
    auto plan = client_.sync(req);
    if (!plan.ok()) return plan.error();

    const std::string& act = plan->action;
    if (act == action::kNone || act == action::kWait || act == action::kUnbound) return Outcome{act};

    if (act == action::kPush || act == action::kConflict) {
        auto uploaded = upload(*t.save, *local, plan->missing);
        if (!uploaded.ok()) return uploaded.error();
        int count = *uploaded;

        std::vector<std::string> missing;
        auto res = client_.commit(req, &missing);
        if (!res.ok() && res.error().code == errcode::kMissingBlobs) {
            // Another device's upload was in flight when we planned, or the
            // server lost a blob. Send what it names and commit once more.
            auto more = upload(*t.save, *local, missing);
            if (!more.ok()) return more.error();
            count += *more;
            res = client_.commit(req);
        }
        if (!res.ok()) return res.error();
        return Outcome{res->action, res->snapshot, count};
    }

    if (act == action::kPull) {
        if (!plan->has_snapshot) return fail("engine: pull without a snapshot");
        const Snapshot& snap = plan->snapshot;
        if (snap.manifest.hash() != snap.content_hash) return fail("engine: server manifest does not match its hash");
        CXS_TRY(restore(*t.save, snap.manifest));

        // Acknowledge what is actually stored now, not what we meant to
        // write, so a mangled write is never recorded as synced.
        auto after = t.save->scan();
        if (!after.ok()) return after.error();
        auto got = Manifest::make(std::move(*after));
        if (!got.ok()) return got.error();
        CXS_TRY(client_.ack(t.profile, plan->line, snap.id, got->hash()));
        return Outcome{act, snap.id};
    }

    return fail("engine: unknown action '" + act + "'");
}

Result<int> Engine::upload(SaveStore& save, const Manifest& m, const std::vector<std::string>& hashes) {
    std::map<std::string, const Entry*> by_hash;
    for (const auto& e : m.entries()) by_hash.emplace(e.sha256, &e);
    for (const auto& h : hashes) {
        auto it = by_hash.find(h);
        if (it == by_hash.end()) return fail("engine: server asked for " + h + ", which this save does not have");
        auto r = save.open(it->second->path);
        if (!r.ok()) return r.error();
        CXS_TRY(client_.put_blob(h, **r, it->second->size));
        log_.info("uploaded " + it->second->path);
    }
    return int(hashes.size());
}

Status Engine::restore(SaveStore& save, const Manifest& m) {
    CXS_TRY(save.begin_replace());
    for (const auto& e : m.entries()) {
        auto w = save.create(e.path, e.size);
        if (!w.ok()) {
            save.abort_replace();
            return w.error();
        }
        VerifyingWriter vw(std::move(*w), e);
        Status st = client_.get_blob(e.sha256, vw);
        if (!st.ok()) {
            save.abort_replace();
            return st;
        }
    }
    Status st = save.commit_replace();
    if (!st.ok()) save.abort_replace();
    return st;
}

}  // namespace crossaver
