#include "transaver/manifest.hpp"

#include <algorithm>

#include "transaver/sha256.hpp"

namespace transaver {
namespace {

constexpr size_t kMaxEntries = 10000;
constexpr size_t kMaxPathLen = 1024;
constexpr uint64_t kMaxFileSize = uint64_t(1) << 30;

// Checks UTF-8 well-formedness: no overlong forms, no surrogates, nothing
// past U+10FFFF. Go's utf8.ValidString applies the same rules.
bool valid_utf8(const std::string& s) {
    size_t i = 0;
    while (i < s.size()) {
        unsigned char c = s[i];
        if (c < 0x80) {
            i++;
            continue;
        }
        size_t extra;
        uint32_t cp, min;
        if ((c & 0xE0) == 0xC0) { extra = 1; cp = c & 0x1F; min = 0x80; }
        else if ((c & 0xF0) == 0xE0) { extra = 2; cp = c & 0x0F; min = 0x800; }
        else if ((c & 0xF8) == 0xF0) { extra = 3; cp = c & 0x07; min = 0x10000; }
        else return false;
        if (i + extra >= s.size()) return false;
        for (size_t k = 1; k <= extra; k++) {
            unsigned char cc = s[i + k];
            if ((cc & 0xC0) != 0x80) return false;
            cp = (cp << 6) | (cc & 0x3F);
        }
        if (cp < min || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF)) return false;
        i += extra + 1;
    }
    return true;
}

}  // namespace

bool is_hash(const std::string& s) {
    if (s.size() != 64) return false;
    for (char c : s) {
        if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) return false;
    }
    return true;
}

Status validate_path(const std::string& p) {
    if (p.empty() || p.size() > kMaxPathLen) return fail("manifest: path length out of range");
    if (!valid_utf8(p)) return fail("manifest: path is not UTF-8: " + p);
    for (unsigned char c : p) {
        if (c < 0x20 || c == 0x7f || c == '\\') return fail("manifest: forbidden character in path: " + p);
    }
    size_t slash = p.find('/');
    if (slash == std::string::npos) return fail("manifest: path has no area: " + p);
    std::string area = p.substr(0, slash);
    if (area != kAreaAccount && area != kAreaDevice) return fail("manifest: unknown area in path: " + p);

    size_t start = slash + 1;
    for (;;) {
        size_t end = p.find('/', start);
        std::string seg = p.substr(start, end == std::string::npos ? std::string::npos : end - start);
        if (seg.empty() || seg == "." || seg == "..") return fail("manifest: bad segment in path: " + p);
        if (end == std::string::npos) break;
        start = end + 1;
    }
    return ok();
}

Result<Manifest> Manifest::make(std::vector<Entry> entries) {
    if (entries.size() > kMaxEntries) return fail("manifest: too many entries");
    // std::string's operator< compares as unsigned bytes, matching Go's
    // string order, which is what the canonical form is defined in.
    std::sort(entries.begin(), entries.end(), [](const Entry& a, const Entry& b) { return a.path < b.path; });
    for (size_t i = 0; i < entries.size(); i++) {
        const Entry& e = entries[i];
        TSV_TRY(validate_path(e.path));
        if (e.size > kMaxFileSize) return fail("manifest: file too large: " + e.path);
        if (!is_hash(e.sha256)) return fail("manifest: bad sha256 for " + e.path);
        if (i > 0 && entries[i - 1].path == e.path) return fail("manifest: duplicate path " + e.path);
    }
    Manifest m;
    m.entries_ = std::move(entries);
    return m;
}

Result<Manifest> Manifest::from_json(const json::Value& array) {
    if (array.type() != json::Value::Type::Array && !array.is_null()) return fail("manifest: not an array");
    std::vector<Entry> entries;
    entries.reserve(array.items().size());
    for (const auto& item : array.items()) {
        int64_t size = item["size"].as_int(-1);
        if (size < 0) return fail("manifest: entry without a size");
        entries.push_back(Entry{item["path"].as_string(), uint64_t(size), item["sha256"].as_string()});
    }
    return make(std::move(entries));
}

std::string Manifest::canonical() const {
    std::string out;
    for (const auto& e : entries_) {
        out += e.sha256;
        out += ' ';
        out += std::to_string(e.size);
        out += ' ';
        out += e.path;
        out += '\n';
    }
    return out;
}

std::string Manifest::hash() const {
    std::string c = canonical();
    return Sha256::hex(c.data(), c.size());
}

json::Value Manifest::to_json() const {
    json::Value arr = json::Value::array();
    for (const auto& e : entries_) {
        json::Value o = json::Value::object();
        o.set("path", json::Value::string(e.path));
        o.set("size", json::Value::integer(int64_t(e.size)));
        o.set("sha256", json::Value::string(e.sha256));
        arr.push(std::move(o));
    }
    return arr;
}

}  // namespace transaver
