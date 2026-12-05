// The content of a save as a sorted list of files. Mirrors
// internal/manifest in Go; the canonical form and the hash must match it
// byte for byte (both test suites check the same vector).
#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "transaver/json.hpp"
#include "transaver/result.hpp"

namespace transaver {

inline constexpr char kAreaAccount[] = "account";
inline constexpr char kAreaDevice[] = "device";
inline constexpr char kEmptyHash[] = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855";

struct Entry {
    std::string path;  // "account/..." or "device/..."
    uint64_t size = 0;
    std::string sha256;  // lowercase hex
};

class Manifest {
public:
    Manifest() = default;

    // Validates and sorts. Rejects bad paths, bad hashes and duplicates.
    static Result<Manifest> make(std::vector<Entry> entries);
    static Result<Manifest> from_json(const json::Value& array);

    const std::vector<Entry>& entries() const { return entries_; }
    bool empty() const { return entries_.empty(); }

    // "<sha256> <size> <path>\n" per entry, in path order.
    std::string canonical() const;
    std::string hash() const;
    json::Value to_json() const;

private:
    std::vector<Entry> entries_;
};

// The same rules as Go's manifest.ValidatePath. A path that passes is safe
// to join onto a save root.
Status validate_path(const std::string& p);
bool is_hash(const std::string& s);

}  // namespace transaver
