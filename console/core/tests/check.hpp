// A few dozen lines of test harness, so the core builds with nothing but a
// compiler and CMake.
#pragma once

#include <cstdio>
#include <functional>
#include <type_traits>
#include <string>
#include <vector>

namespace check {

struct Case {
    const char* name;
    std::function<void()> fn;
};

inline std::vector<Case>& cases() {
    static std::vector<Case> c;
    return c;
}

inline int& failures() {
    static int f = 0;
    return f;
}

struct Register {
    Register(const char* name, std::function<void()> fn) { cases().push_back({name, std::move(fn)}); }
};

inline void report(const char* file, int line, const std::string& what) {
    std::fprintf(stderr, "  %s:%d: %s\n", file, line, what.c_str());
    failures()++;
}

inline int run_all() {
    int failed_cases = 0;
    for (auto& c : cases()) {
        int before = failures();
        c.fn();
        bool ok = failures() == before;
        std::fprintf(stderr, "%s %s\n", ok ? "ok  " : "FAIL", c.name);
        if (!ok) failed_cases++;
    }
    std::fprintf(stderr, "%zu cases, %d failed\n", cases().size(), failed_cases);
    return failed_cases == 0 ? 0 : 1;
}

}  // namespace check

#define CHECK_CAT2(a, b) a##b
#define CHECK_CAT(a, b) CHECK_CAT2(a, b)
#define TEST(name)                                                                \
    static void CHECK_CAT(test_, name)();                                         \
    static check::Register CHECK_CAT(reg_, name)(#name, CHECK_CAT(test_, name)); \
    static void CHECK_CAT(test_, name)()

#define EXPECT(cond)                                                \
    do {                                                            \
        if (!(cond)) check::report(__FILE__, __LINE__, #cond);      \
    } while (0)

#define EXPECT_EQ(a, b)                                                                    \
    do {                                                                                   \
        auto check_a_ = (a);                                                               \
        auto check_b_ = (b);                                                               \
        if (!(check_a_ == check_b_))                                                       \
            check::report(__FILE__, __LINE__, std::string(#a " == " #b) + "\n    got:  " + \
                                                  check::show(check_a_) + "\n    want: " +  \
                                                  check::show(check_b_));                   \
    } while (0)

namespace check {
inline std::string show(const std::string& s) { return "\"" + s + "\""; }
inline std::string show(const char* s) { return show(std::string(s)); }
template <class T>
std::string show(const T& v) {
    if constexpr (std::is_arithmetic_v<T>) return std::to_string(v);
    else return "<value>";
}
}  // namespace check
