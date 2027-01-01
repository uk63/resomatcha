#pragma once
#include <string>
#include <vector>
namespace resomatcha {
struct WavInput { unsigned rate; std::vector<float> samples; };
// channel is 1-based; zero requires mono. Strict bounded RIFF/WAVE decoder.
WavInput read_capture_wav(const std::string& path, unsigned channel, unsigned maxSeconds);
}
