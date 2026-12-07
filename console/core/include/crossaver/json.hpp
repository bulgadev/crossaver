// A small JSON reader and writer for the protocol's messages.
//
// The reader builds a tree, with limits on input size and nesting depth so
// a broken or hostile server can't exhaust a console's memory. Numbers are
// integers: the protocol never sends fractions, and a value that isn't an
// integer is rejected rather than rounded.
#pragma once

#include <cstdint>
#include <memory>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

#include "crossaver/result.hpp"

namespace crossaver::json {

class Value {
public:
    enum class Type { Null, Bool, Int, String, Array, Object };

    Value() = default;
    static Value boolean(bool b);
    static Value integer(int64_t i);
    static Value string(std::string s);
    static Value array();
    static Value object();

    Type type() const { return type_; }
    bool is_null() const { return type_ == Type::Null; }

    // Accessors return a default for the wrong type, so reading an optional
    // field is one line. Required fields are checked by the caller.
    bool as_bool(bool def = false) const { return type_ == Type::Bool ? b_ : def; }
    int64_t as_int(int64_t def = 0) const { return type_ == Type::Int ? i_ : def; }
    const std::string& as_string() const;
    const std::vector<Value>& items() const;
    const std::vector<std::pair<std::string, Value>>& fields() const;

    // Object lookup. Returns a null value when the key is absent.
    const Value& operator[](std::string_view key) const;
    bool has(std::string_view key) const;

    void push(Value v);
    void set(std::string key, Value v);

private:
    Type type_ = Type::Null;
    bool b_ = false;
    int64_t i_ = 0;
    std::string s_;
    std::vector<Value> items_;
    std::vector<std::pair<std::string, Value>> fields_;
};

struct Limits {
    size_t max_bytes = 8 << 20;
    int max_depth = 16;
};

Result<Value> parse(std::string_view text, Limits limits = {});

// Serialise compactly. Strings are escaped per RFC 8259; non-ASCII UTF-8
// passes through unchanged.
std::string write(const Value& v);

}  // namespace crossaver::json
