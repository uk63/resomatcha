#pragma once
#include "core.hpp"
#include "instrument.hpp"
#include <cstddef>
#include <array>
#include <string>
namespace resomatcha {
// Capture errors are stable UI values. No recording data is stored on disk.
enum CaptureError { CaptureOK=0, CaptureTooShort=1, CaptureClipped=2, CaptureNotes=3, CaptureIO=4, CaptureInternal=5, CapturePitch=6, CaptureMultiple=7 };
// Noise status: 0 disabled/unavailable, 1 measured, 2 quiet lead-in missing, 3 insufficient evidence.
struct CaptureResult { Profile profile{}; int error=CaptureInternal; unsigned notes=0, unique=0, quality=0; double peak=0; int midi=-1; double noiseDb=-121, snrDb=-121; unsigned noiseStatus=0; };
CaptureResult capture(const float* audio, size_t count, double rate, double harmonicSnrDb=0, unsigned instrument=0);
CaptureResult capture_reference(const float*,size_t,double);
CaptureResult capture_note(const float*,size_t,double,int,double harmonicSnrDb=0, unsigned instrument=0);
CaptureResult combine_instrument_notes(const CaptureResult*,size_t,unsigned);
CaptureResult combine_notes(const std::array<CaptureResult,36>&);
bool valid_capture_name(const char*, size_t) noexcept;
std::string save_capture(const Profile&, bool target, const std::string& name = {}, unsigned pickup = 0, const GuidedProfiles* positions = nullptr, unsigned instrument = 0);
std::string save_capture_file(const Profile&,const std::string&,const GuidedProfiles* positions=nullptr);
}
