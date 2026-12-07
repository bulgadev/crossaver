#include "crossaver/json.hpp"

#include <limits>

namespace crossaver::json {

Value Value::boolean(bool b) {
    Value v;
    v.type_ = Type::Bool;
    v.b_ = b;
    return v;
}

Value Value::integer(int64_t i) {
    Value v;
    v.type_ = Type::Int;
    v.i_ = i;
    return v;
}

Value Value::string(std::string s) {
    Value v;
    v.type_ = Type::String;
    v.s_ = std::move(s);
    return v;
}

Value Value::array() {
    Value v;
    v.type_ = Type::Array;
    return v;
}

Value Value::object() {
    Value v;
    v.type_ = Type::Object;
    return v;
}

const std::string& Value::as_string() const {
    static const std::string empty;
    return type_ == Type::String ? s_ : empty;
}

const std::vector<Value>& Value::items() const {
    static const std::vector<Value> empty;
    return type_ == Type::Array ? items_ : empty;
}

const Value& Value::operator[](std::string_view key) const {
    static const Value null;
    if (type_ != Type::Object) return null;
    for (const auto& [k, v] : fields_) {
        if (k == key) return v;
    }
    return null;
}

bool Value::has(std::string_view key) const {
    if (type_ != Type::Object) return false;
    for (const auto& f : fields_) {
        if (f.first == key) return true;
    }
    return false;
}

const std::vector<std::pair<std::string, Value>>& Value::fields() const {
    static const std::vector<std::pair<std::string, Value>> empty;
    return type_ == Type::Object ? fields_ : empty;
}

void Value::push(Value v) { items_.push_back(std::move(v)); }

void Value::set(std::string key, Value v) {
    for (auto& f : fields_) {
        if (f.first == key) {
            f.second = std::move(v);
            return;
        }
    }
    fields_.emplace_back(std::move(key), std::move(v));
}

namespace {

class Parser {
public:
    Parser(std::string_view s, Limits l) : s_(s), limits_(l) {}

    Result<Value> run() {
        if (s_.size() > limits_.max_bytes) return fail("json: input too large");
        auto v = value(0);
        if (!v.ok()) return v;
        skip_ws();
        if (pos_ != s_.size()) return error("trailing data");
        return v;
    }

private:
    Error error(const char* what) {
        return fail(std::string("json: ") + what + " at byte " + std::to_string(pos_));
    }

    void skip_ws() {
        while (pos_ < s_.size() && (s_[pos_] == ' ' || s_[pos_] == '\t' || s_[pos_] == '\n' || s_[pos_] == '\r'))
            pos_++;
    }

    bool literal(std::string_view word) {
        if (s_.substr(pos_, word.size()) != word) return false;
        pos_ += word.size();
        return true;
    }

    Result<Value> value(int depth) {
        if (depth > limits_.max_depth) return error("nested too deeply");
        skip_ws();
        if (pos_ >= s_.size()) return error("unexpected end");
        char c = s_[pos_];
        if (c == '{') return object(depth);
        if (c == '[') return array(depth);
        if (c == '"') {
            auto str = string();
            if (!str.ok()) return str.error();
            return Value::string(std::move(*str));
        }
        if (c == '-' || (c >= '0' && c <= '9')) return number();
        if (literal("true")) return Value::boolean(true);
        if (literal("false")) return Value::boolean(false);
        if (literal("null")) return Value();
        return error("unexpected character");
    }

    Result<Value> object(int depth) {
        pos_++;  // '{'
        Value obj = Value::object();
        skip_ws();
        if (pos_ < s_.size() && s_[pos_] == '}') {
            pos_++;
            return obj;
        }
        for (;;) {
            skip_ws();
            if (pos_ >= s_.size() || s_[pos_] != '"') return error("expected a key");
            auto key = string();
            if (!key.ok()) return key.error();
            skip_ws();
            if (pos_ >= s_.size() || s_[pos_] != ':') return error("expected ':'");
            pos_++;
            auto v = value(depth + 1);
            if (!v.ok()) return v;
            obj.set(std::move(*key), std::move(*v));
            skip_ws();
            if (pos_ < s_.size() && s_[pos_] == ',') {
                pos_++;
                continue;
            }
            if (pos_ < s_.size() && s_[pos_] == '}') {
                pos_++;
                return obj;
            }
            return error("expected ',' or '}'");
        }
    }

    Result<Value> array(int depth) {
        pos_++;  // '['
        Value arr = Value::array();
        skip_ws();
        if (pos_ < s_.size() && s_[pos_] == ']') {
            pos_++;
            return arr;
        }
        for (;;) {
            auto v = value(depth + 1);
            if (!v.ok()) return v;
            arr.push(std::move(*v));
            skip_ws();
            if (pos_ < s_.size() && s_[pos_] == ',') {
                pos_++;
                continue;
            }
            if (pos_ < s_.size() && s_[pos_] == ']') {
                pos_++;
                return arr;
            }
            return error("expected ',' or ']'");
        }
    }

    Result<Value> number() {
        size_t start = pos_;
        bool neg = false;
        if (s_[pos_] == '-') {
            neg = true;
            pos_++;
        }
        if (pos_ >= s_.size() || s_[pos_] < '0' || s_[pos_] > '9') return error("bad number");
        if (s_[pos_] == '0' && pos_ + 1 < s_.size() && s_[pos_ + 1] >= '0' && s_[pos_ + 1] <= '9')
            return error("leading zero");
        uint64_t mag = 0;
        const uint64_t limit = neg ? uint64_t(std::numeric_limits<int64_t>::max()) + 1
                                   : uint64_t(std::numeric_limits<int64_t>::max());
        while (pos_ < s_.size() && s_[pos_] >= '0' && s_[pos_] <= '9') {
            uint64_t d = uint64_t(s_[pos_] - '0');
            if (mag > (limit - d) / 10) return error("number out of range");
            mag = mag * 10 + d;
            pos_++;
        }
        if (pos_ < s_.size() && (s_[pos_] == '.' || s_[pos_] == 'e' || s_[pos_] == 'E')) {
            pos_ = start;
            return error("fractional numbers are not used by the protocol");
        }
        if (neg) return Value::integer(mag == limit ? std::numeric_limits<int64_t>::min() : -int64_t(mag));
        return Value::integer(int64_t(mag));
    }

    static void put_utf8(std::string& out, uint32_t cp) {
        if (cp < 0x80) {
            out += char(cp);
        } else if (cp < 0x800) {
            out += char(0xC0 | (cp >> 6));
            out += char(0x80 | (cp & 0x3F));
        } else if (cp < 0x10000) {
            out += char(0xE0 | (cp >> 12));
            out += char(0x80 | ((cp >> 6) & 0x3F));
            out += char(0x80 | (cp & 0x3F));
        } else {
            out += char(0xF0 | (cp >> 18));
            out += char(0x80 | ((cp >> 12) & 0x3F));
            out += char(0x80 | ((cp >> 6) & 0x3F));
            out += char(0x80 | (cp & 0x3F));
        }
    }

    Result<uint32_t> hex4() {
        if (pos_ + 4 > s_.size()) return error("short \\u escape");
        uint32_t v = 0;
        for (int i = 0; i < 4; i++) {
            char c = s_[pos_++];
            v <<= 4;
            if (c >= '0' && c <= '9') v |= uint32_t(c - '0');
            else if (c >= 'a' && c <= 'f') v |= uint32_t(c - 'a' + 10);
            else if (c >= 'A' && c <= 'F') v |= uint32_t(c - 'A' + 10);
            else return error("bad \\u escape");
        }
        return v;
    }

    Result<std::string> string() {
        pos_++;  // opening quote
        std::string out;
        while (pos_ < s_.size()) {
            char c = s_[pos_++];
            if (c == '"') return out;
            if (static_cast<unsigned char>(c) < 0x20) return error("control character in string");
            if (c != '\\') {
                out += c;
                continue;
            }
            if (pos_ >= s_.size()) break;
            char e = s_[pos_++];
            switch (e) {
                case '"': out += '"'; break;
                case '\\': out += '\\'; break;
                case '/': out += '/'; break;
                case 'b': out += '\b'; break;
                case 'f': out += '\f'; break;
                case 'n': out += '\n'; break;
                case 'r': out += '\r'; break;
                case 't': out += '\t'; break;
                case 'u': {
                    auto hi = hex4();
                    if (!hi.ok()) return hi.error();
                    uint32_t cp = *hi;
                    if (cp >= 0xD800 && cp <= 0xDBFF) {
                        if (!literal("\\u")) return error("lone high surrogate");
                        auto lo = hex4();
                        if (!lo.ok()) return lo.error();
                        if (*lo < 0xDC00 || *lo > 0xDFFF) return error("bad low surrogate");
                        cp = 0x10000 + ((cp - 0xD800) << 10) + (*lo - 0xDC00);
                    } else if (cp >= 0xDC00 && cp <= 0xDFFF) {
                        return error("lone low surrogate");
                    }
                    put_utf8(out, cp);
                    break;
                }
                default:
                    return error("bad escape");
            }
        }
        return error("unterminated string");
    }

    std::string_view s_;
    Limits limits_;
    size_t pos_ = 0;
};

void write_string(std::string& out, const std::string& s) {
    static const char digits[] = "0123456789abcdef";
    out += '"';
    for (unsigned char c : s) {
        switch (c) {
            case '"': out += "\\\""; break;
            case '\\': out += "\\\\"; break;
            case '\n': out += "\\n"; break;
            case '\r': out += "\\r"; break;
            case '\t': out += "\\t"; break;
            default:
                if (c < 0x20) {
                    out += "\\u00";
                    out += digits[c >> 4];
                    out += digits[c & 15];
                } else {
                    out += char(c);
                }
        }
    }
    out += '"';
}

void write_value(std::string& out, const Value& v) {
    switch (v.type()) {
        case Value::Type::Null: out += "null"; break;
        case Value::Type::Bool: out += v.as_bool() ? "true" : "false"; break;
        case Value::Type::Int: out += std::to_string(v.as_int()); break;
        case Value::Type::String: write_string(out, v.as_string()); break;
        case Value::Type::Array: {
            out += '[';
            bool first = true;
            for (const auto& item : v.items()) {
                if (!first) out += ',';
                first = false;
                write_value(out, item);
            }
            out += ']';
            break;
        }
        case Value::Type::Object: {
            out += '{';
            bool first = true;
            for (const auto& [k, item] : v.fields()) {
                if (!first) out += ',';
                first = false;
                write_string(out, k);
                out += ':';
                write_value(out, item);
            }
            out += '}';
            break;
        }
    }
}

}  // namespace

Result<Value> parse(std::string_view text, Limits limits) { return Parser(text, limits).run(); }

std::string write(const Value& v) {
    std::string out;
    write_value(out, v);
    return out;
}

}  // namespace crossaver::json
