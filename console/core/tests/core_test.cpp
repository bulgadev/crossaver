#include <algorithm>
#include <cstring>
#include <map>
#include <string>

#include "check.hpp"
#include "crossaver/client.hpp"
#include "crossaver/folder_store.hpp"
#include "crossaver/http.hpp"
#include "crossaver/json.hpp"
#include "crossaver/manifest.hpp"
#include "crossaver/sha256.hpp"

using namespace crossaver;

// --- sha256 -----------------------------------------------------------------

TEST(sha256_known_vectors) {
    EXPECT_EQ(Sha256::hex("", 0), std::string(kEmptyHash));
    EXPECT_EQ(Sha256::hex("abc", 3), std::string("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"));
    std::string two_blocks = "abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq";
    EXPECT_EQ(Sha256::hex(two_blocks.data(), two_blocks.size()),
              std::string("248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1"));
}

TEST(sha256_incremental_matches_one_shot) {
    std::string a(1000000, 'a');
    Sha256 h;
    // Odd piece sizes cross block boundaries in every way.
    for (size_t i = 0; i < a.size();) {
        size_t n = std::min<size_t>(1 + i % 97, a.size() - i);
        h.update(a.data() + i, n);
        i += n;
    }
    auto d = h.finish();
    EXPECT_EQ(to_hex(d.data(), d.size()), std::string("cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0"));
}

// --- manifest ---------------------------------------------------------------

// The same vector as internal/manifest/manifest_test.go.
TEST(manifest_matches_go) {
    auto m = Manifest::make({
        {"device/b.bin", 2, std::string(64, 'b')},
        {"account/save0.dat", 10, std::string(64, 'a')},
    });
    EXPECT(m.ok());
    EXPECT_EQ(m->canonical(), std::string(64, 'a') + " 10 account/save0.dat\n" + std::string(64, 'b') +
                                  " 2 device/b.bin\n");
    EXPECT_EQ(m->hash(), std::string("7836286eb057c75ae6171a610a905511fe5c8efd3ed697ab268c3d32c05b2986"));
    EXPECT_EQ(Manifest().hash(), std::string(kEmptyHash));
}

TEST(manifest_sorts_bytewise) {
    // 'Z' (0x5a) sorts before 'a' (0x61); UTF-8 (0xc3...) after both.
    std::string h(64, '0');
    auto m = Manifest::make({{"account/\xc3\xa9", 1, h}, {"account/a", 1, h}, {"account/Z", 1, h}});
    EXPECT(m.ok());
    EXPECT_EQ(m->entries()[0].path, std::string("account/Z"));
    EXPECT_EQ(m->entries()[2].path, std::string("account/\xc3\xa9"));
}

TEST(manifest_rejects_bad_paths) {
    const char* bad[] = {
        "",           "save.dat",        "other/x",         "account/",       "account//x",
        "account/..", "account/../x",    "account/./x",     "account/a\\b",   "account/a\nb",
        "device",     "account/\xff",    "account/\xc0\xaf", "account/\xed\xa0\x80",
    };
    for (const char* p : bad) {
        if (validate_path(p).ok()) check::report(__FILE__, __LINE__, std::string("accepted ") + p);
    }
    EXPECT(validate_path("account/sub dir/file.bin").ok());
    EXPECT(validate_path("device/\xe3\x82\xbb\xe3\x83\xbc\xe3\x83\x96").ok());
}

TEST(manifest_rejects_duplicates_and_bad_hashes) {
    std::string h(64, 'c');
    EXPECT(!Manifest::make({{"account/a", 1, h}, {"account/a", 2, h}}).ok());
    EXPECT(!Manifest::make({{"account/a", 1, std::string(64, 'C')}}).ok());
    EXPECT(!Manifest::make({{"account/a", 1, "abc"}}).ok());
}

TEST(manifest_json_round_trip) {
    std::string h(64, 'd');
    auto m = Manifest::make({{"account/x", 7, h}});
    auto text = json::write(m->to_json());
    EXPECT_EQ(text, "[{\"path\":\"account/x\",\"size\":7,\"sha256\":\"" + h + "\"}]");
    auto back = Manifest::from_json(*json::parse(text));
    EXPECT(back.ok());
    EXPECT_EQ(back->hash(), m->hash());
    // Go encodes an empty manifest as null; both mean "no files".
    EXPECT(Manifest::from_json(*json::parse("null")).ok());
}

// --- json -------------------------------------------------------------------

TEST(json_parses_protocol_shapes) {
    auto v = json::parse(R"({"action":"pull","line":12,"missing":["a","b"],"snapshot":{"id":3},"x":null,"ok":true})");
    EXPECT(v.ok());
    EXPECT_EQ((*v)["action"].as_string(), std::string("pull"));
    EXPECT_EQ((*v)["line"].as_int(), int64_t(12));
    EXPECT_EQ((*v)["missing"].items().size(), size_t(2));
    EXPECT_EQ((*v)["snapshot"]["id"].as_int(), int64_t(3));
    EXPECT((*v)["x"].is_null());
    EXPECT((*v)["absent"].is_null());
    EXPECT((*v)["ok"].as_bool());
}

TEST(json_strings_and_escapes) {
    auto v = json::parse(R"(["a\"b\\c\n", "\u00e9\u30bb", "\ud83c\udfae"])");
    EXPECT(v.ok());
    EXPECT_EQ(v->items()[0].as_string(), std::string("a\"b\\c\n"));
    EXPECT_EQ(v->items()[1].as_string(), std::string("\xc3\xa9\xe3\x82\xbb"));
    EXPECT_EQ(v->items()[2].as_string(), std::string("\xf0\x9f\x8e\xae"));
    EXPECT_EQ(json::write(json::Value::string("q\"\x01")), std::string("\"q\\\"\\u0001\""));
}

TEST(json_rejects_garbage_and_limits) {
    const char* bad[] = {"", "{", "[1,]", "{\"a\" 1}", "01", "1.5", "1e3", "\"\\ud800\"", "\"\x01\"", "[1] x",
                         "99999999999999999999", "tru"};
    for (const char* s : bad) {
        if (json::parse(s).ok()) check::report(__FILE__, __LINE__, std::string("parsed ") + s);
    }
    std::string deep(100, '[');
    deep += std::string(100, ']');
    EXPECT(!json::parse(deep).ok());
    EXPECT(json::parse("-9223372036854775808").ok());
    EXPECT(!json::parse("9223372036854775808").ok());
}

// --- http -------------------------------------------------------------------

class StringSource : public ByteSource {
public:
    explicit StringSource(std::string s, size_t step = 3) : s_(std::move(s)), step_(step) {}
    Result<size_t> read(char* buf, size_t n) override {
        size_t take = std::min({n, step_, s_.size() - pos_});
        std::memcpy(buf, s_.data() + pos_, take);
        pos_ += take;
        return take;
    }

private:
    std::string s_;
    size_t step_;
    size_t pos_ = 0;
};

class StringSink : public Writer {
public:
    Status write(const void* d, size_t n) override {
        data.append(static_cast<const char*>(d), n);
        return ok();
    }
    Status close() override {
        closed++;
        return ok();
    }
    std::string data;
    int closed = 0;
};

TEST(http_content_length) {
    StringSource src("HTTP/1.1 200 OK\r\nContent-Length: 5\r\nX: y\r\n\r\nhelloEXTRA");
    auto r = read_response(src, nullptr);
    EXPECT(r.ok());
    EXPECT_EQ(r->status, 200);
    EXPECT_EQ(r->body, std::string("hello"));
}

TEST(http_chunked_into_sink) {
    StringSource src("HTTP/1.1 200 OK\r\ntransfer-encoding: chunked\r\n\r\n4\r\nWiki\r\n6;x=1\r\npedia \r\n0\r\nT: v\r\n\r\n");
    StringSink sink;
    auto r = read_response(src, &sink);
    EXPECT(r.ok());
    EXPECT_EQ(sink.data, std::string("Wikipedia "));
    EXPECT_EQ(sink.closed, 1);
}

TEST(http_error_body_not_sent_to_sink) {
    StringSource src("HTTP/1.1 404 Not Found\r\nContent-Length: 2\r\n\r\n{}");
    StringSink sink;
    auto r = read_response(src, &sink);
    EXPECT(r.ok());
    EXPECT_EQ(r->status, 404);
    EXPECT_EQ(r->body, std::string("{}"));
    EXPECT(sink.data.empty());
}

TEST(http_truncated_body_fails) {
    StringSource src("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nshort");
    EXPECT(!read_response(src, nullptr).ok());
}

TEST(url_parsing) {
    auto u = parse_url("http://192.168.1.20:8420/");
    EXPECT(u.ok());
    EXPECT_EQ(u->host, std::string("192.168.1.20"));
    EXPECT_EQ(int(u->port), 8420);
    EXPECT_EQ(u->base_path, std::string(""));
    auto p = parse_url("http://saves.lan/crossaver");
    EXPECT_EQ(int(p->port), 80);
    EXPECT_EQ(p->base_path, std::string("/crossaver"));
    EXPECT(!p->tls);
    auto s = parse_url("https://saves.example.com");
    if (kHttpsSupported) {
        EXPECT(s.ok() && s->tls);
        EXPECT_EQ(int(s->port), 443);
        EXPECT_EQ(s->host, std::string("saves.example.com"));
        auto sp = parse_url("https://saves.example.com:8443/x/");
        EXPECT_EQ(int(sp->port), 8443);
        EXPECT_EQ(sp->base_path, std::string("/x"));
    } else {
        EXPECT(!s.ok());
    }
    EXPECT(!parse_url("http://x:0").ok());
    EXPECT(!parse_url("http://x:99999").ok());
    EXPECT(!parse_url("ftp://x").ok());
}

// --- folder store -----------------------------------------------------------

static std::string temp_dir() {
    char tmpl[] = "/tmp/cxs-core-test-XXXXXX";
    return mkdtemp(tmpl);
}

static Status write_all(SaveStore& s, const std::map<std::string, std::string>& files) {
    CXS_TRY(s.begin_replace());
    for (const auto& [path, data] : files) {
        auto w = s.create(path, data.size());
        if (!w.ok()) return w.error();
        CXS_TRY((*w)->write(data.data(), data.size()));
        CXS_TRY((*w)->close());
    }
    return s.commit_replace();
}

TEST(folder_store_replace_and_scan) {
    std::string dir = temp_dir();
    FolderStore s({{"account", dir + "/acct"}, {"device", dir + "/dev"}});
    EXPECT(write_all(s, {{"account/a.sav", "one"}, {"account/sub/b.sav", "two"}}).ok());
    auto entries = s.scan();
    EXPECT(entries.ok());
    EXPECT_EQ(entries->size(), size_t(2));
    // No device files: its folder must not be created.
    EXPECT(!fsutil::exists(dir + "/dev"));

    EXPECT(write_all(s, {{"account/c.sav", "three"}}).ok());
    auto m = Manifest::make(*s.scan());
    EXPECT_EQ(m->entries().size(), size_t(1));
    EXPECT_EQ(m->entries()[0].path, std::string("account/c.sav"));
    EXPECT_EQ(m->entries()[0].sha256, Sha256::hex("three", 5));
    (void)fsutil::remove_all(dir);
}

TEST(folder_store_abort_keeps_old_save) {
    std::string dir = temp_dir();
    FolderStore s({{"account", dir + "/acct"}});
    EXPECT(write_all(s, {{"account/keep.sav", "old"}}).ok());
    EXPECT(s.begin_replace().ok());
    auto w = s.create("account/new.sav", 3);
    EXPECT(w.ok());
    s.abort_replace();
    auto m = Manifest::make(*s.scan());
    EXPECT_EQ(m->entries().size(), size_t(1));
    EXPECT_EQ(m->entries()[0].path, std::string("account/keep.sav"));
    EXPECT(!fsutil::exists(dir + "/acct.crossaver-new"));
    (void)fsutil::remove_all(dir);
}

TEST(folder_store_recovers_interrupted_swap) {
    std::string dir = temp_dir();
    // Crash after moving the old save aside but before moving the new one
    // in: the old save must come back.
    EXPECT(fsutil::write_file(dir + "/acct.crossaver-old/x.sav", "old").ok());
    EXPECT(fsutil::write_file(dir + "/acct.crossaver-new/x.sav", "half written").ok());
    FolderStore s({{"account", dir + "/acct"}});
    auto m = Manifest::make(*s.scan());
    EXPECT_EQ(m->entries().size(), size_t(1));
    EXPECT_EQ(*fsutil::read_file(dir + "/acct/x.sav"), std::string("old"));
    EXPECT(!fsutil::exists(dir + "/acct.crossaver-new"));
    (void)fsutil::remove_all(dir);
}

class HookedStore : public FolderStore {
public:
    using FolderStore::FolderStore;
    std::vector<std::string> prepared;
    int committed = 0;

protected:
    Status prepare_staged(const std::string& dir) override {
        // Everything must already be written when this runs.
        if (!fsutil::exists(dir + "/f.sav")) return fail("prepare_staged ran before the files were written");
        prepared.push_back(dir);
        return ok();
    }
    Status after_commit() override {
        committed++;
        return ok();
    }
};

TEST(folder_store_hooks) {
    std::string dir = temp_dir();
    HookedStore s({{"account", dir + "/acct"}});
    EXPECT(write_all(s, {{"account/f.sav", "x"}}).ok());
    EXPECT_EQ(s.prepared.size(), size_t(1));
    EXPECT_EQ(s.prepared[0], dir + "/acct.crossaver-new");
    EXPECT_EQ(s.committed, 1);
    (void)fsutil::remove_all(dir);
}

TEST(folder_store_refuses_escape) {
    std::string dir = temp_dir();
    FolderStore s({{"account", dir + "/acct"}});
    EXPECT(s.begin_replace().ok());
    EXPECT(!s.create("account/../../etc/x", 1).ok());
    EXPECT(!s.create("device/x", 1).ok());
    s.abort_replace();
    (void)fsutil::remove_all(dir);
}

TEST(pair_start_link_page) {
    PairStart p;
    EXPECT_EQ(p.link_page(), std::string());
    p.link_url = "http://192.168.1.5:8420/link?code=K7QM-4XPR";
    EXPECT_EQ(p.link_page(), std::string("http://192.168.1.5:8420/link"));
}

int main() { return check::run_all(); }
