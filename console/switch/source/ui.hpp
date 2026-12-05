// Drawing on the libnx text console: 80 columns by 45 rows, ASCII, with
// ANSI colours.
#pragma once

#include <string>

namespace ui {

inline constexpr int kCols = 80;
inline constexpr int kRows = 45;

namespace color {
inline constexpr char kReset[] = "\x1b[0m";
inline constexpr char kDim[] = "\x1b[37;2m";
inline constexpr char kBold[] = "\x1b[1m";
inline constexpr char kRed[] = "\x1b[31;1m";
inline constexpr char kGreen[] = "\x1b[32;1m";
inline constexpr char kYellow[] = "\x1b[33;1m";
inline constexpr char kCyan[] = "\x1b[36;1m";
inline constexpr char kInverse[] = "\x1b[7m";
}  // namespace color

void clear();
// Moves the cursor; row and col count from 1.
void at(int row, int col);
void rule(int row);
// Prints s cut to width columns, padded with spaces when pad is set.
void text(const std::string& s, int width, bool pad = false);
std::string fit(const std::string& s, int width);
void header(const std::string& right);
void footer(const std::string& hints);
// Shows the system keyboard. Returns false if cancelled.
bool keyboard(const std::string& header, const std::string& initial, std::string* out);
void present();

}  // namespace ui
