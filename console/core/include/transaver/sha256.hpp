// SHA-256 (FIPS 180-4), portable and dependency-free, so the same code
// hashes saves on the Switch, the Wii U (big-endian) and in native tests.
#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <string>

namespace transaver {

class Sha256 {
public:
    Sha256();
    void update(const void* data, size_t len);
    std::array<uint8_t, 32> finish();

    // Lowercase hex digest of a whole buffer.
    static std::string hex(const void* data, size_t len);

private:
    void block(const uint8_t* p);

    uint32_t h_[8];
    uint8_t buf_[64];
    size_t buf_len_ = 0;
    uint64_t total_ = 0;
};

std::string to_hex(const uint8_t* data, size_t len);

}  // namespace transaver
