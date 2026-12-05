#include "ui.hpp"

#include <switch.h>

#include <cstdio>

namespace ui {

void clear() { std::printf("\x1b[2J\x1b[H"); }

void at(int row, int col) { std::printf("\x1b[%d;%dH", row, col); }

void rule(int row) {
    at(row, 1);
    std::printf("%s", color::kDim);
    for (int i = 0; i < kCols; i++) std::putchar('-');
    std::printf("%s", color::kReset);
}

std::string fit(const std::string& s, int width) {
    if (width <= 0) return "";
    if (int(s.size()) <= width) return s;
    if (width <= 3) return s.substr(0, width);
    return s.substr(0, width - 3) + "...";
}

void text(const std::string& s, int width, bool pad) {
    std::string t = fit(s, width);
    if (pad) t.resize(width, ' ');
    std::fputs(t.c_str(), stdout);
}

void header(const std::string& right) {
    at(1, 2);
    std::printf("%stransaver%s", color::kBold, color::kReset);
    std::string r = fit(right, kCols - 14);
    at(1, kCols - int(r.size()));
    std::printf("%s%s%s", color::kDim, r.c_str(), color::kReset);
    rule(2);
}

void footer(const std::string& hints) {
    rule(kRows - 1);
    at(kRows, 2);
    text(hints, kCols - 2);
}

bool keyboard(const std::string& header, const std::string& initial, std::string* out) {
    SwkbdConfig kbd;
    if (R_FAILED(swkbdCreate(&kbd, 0))) return false;
    swkbdConfigMakePresetDefault(&kbd);
    swkbdConfigSetHeaderText(&kbd, header.c_str());
    swkbdConfigSetInitialText(&kbd, initial.c_str());
    swkbdConfigSetStringLenMax(&kbd, 200);
    char buf[256] = {};
    ::Result rc = swkbdShow(&kbd, buf, sizeof buf);
    swkbdClose(&kbd);
    if (R_FAILED(rc)) return false;
    *out = buf;
    return true;
}

void present() { consoleUpdate(nullptr); }

}  // namespace ui
