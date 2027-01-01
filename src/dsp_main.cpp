#include "dsp_cli.hpp"
#include <iostream>
#include <string_view>

namespace {
constexpr const char* kDspUsage =
    "usage: resomatcha-dsp <ir|capture|quality> [args...]\n"
    "Internal DSP executable invoked by resomatcha and resomatcha-studio.\n";
}

int main(int argc, char** argv) {
 if (argc < 2) {
  std::cerr << kDspUsage;
  return 2;
 }
 std::string_view cmd = argv[1];
 if (cmd == "--help" || cmd == "-h") {
  std::cout << kDspUsage;
  return 0;
 }
 if (cmd == "ir") return resomatcha::cli::run_ir(argc - 1, argv + 1);
 if (cmd == "capture") return resomatcha::cli::run_capture(argc - 1, argv + 1);
 if (cmd == "quality") return resomatcha::cli::run_quality(argc - 1, argv + 1);
 std::cerr << "resomatcha-dsp: unknown subcommand: " << cmd << '\n' << kDspUsage;
 return 2;
}
