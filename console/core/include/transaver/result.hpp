// Error handling for the console core. Console builds have exceptions off,
// so every fallible call returns a Result.
#pragma once

#include <string>
#include <utility>
#include <variant>

namespace transaver {

struct Error {
    std::string message;
    // Set when the error came from the server.
    int http_status = 0;
    std::string code;  // protocol error code, e.g. "retry"
};

template <class T>
class [[nodiscard]] Result {
public:
    Result(T value) : v_(std::move(value)) {}
    Result(Error err) : v_(std::move(err)) {}

    bool ok() const { return v_.index() == 0; }
    explicit operator bool() const { return ok(); }

    T& value() { return std::get<0>(v_); }
    const T& value() const { return std::get<0>(v_); }
    T& operator*() { return value(); }
    T* operator->() { return &value(); }

    const Error& error() const { return std::get<1>(v_); }

private:
    std::variant<T, Error> v_;
};

// Status is a Result with no value.
struct Unit {};
using Status = Result<Unit>;

inline Status ok() { return Unit{}; }
inline Error fail(std::string message) {
    Error e;
    e.message = std::move(message);
    return e;
}

}  // namespace transaver

// Propagate an error from an expression returning Result or Status.
#define TSV_TRY(expr)                              \
    do {                                           \
        auto tsv_try_ = (expr);                    \
        if (!tsv_try_.ok()) return tsv_try_.error(); \
    } while (0)
