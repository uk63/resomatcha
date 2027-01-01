#pragma once
#include <cstdint>
#include <vector>
#include <array>
#include <string>
#include <istream>
namespace resomatcha {
inline constexpr std::uint64_t kMaxProfileBytes = 64ull * 1024 * 1024;
inline constexpr std::uint64_t kMaxGTP3Bytes    = 24ull * 1024 * 1024;
inline constexpr std::uint64_t kMaxLegacyBytes  = 2000000ull;
inline constexpr size_t kMaxTokenBytes          = 256;
inline constexpr size_t kMaxMetadataLineBytes   = 256;
using Vec=std::vector<double>;
struct CaptureMetadata { unsigned method=0,instrument=0,pickup=0; double rate=0,noise=0; bool operator==(const CaptureMetadata&) const = default; };
void validate_metadata(const CaptureMetadata&);
std::string profile_tag(std::istream&, CaptureMetadata&);
void require_merge_metadata(const CaptureMetadata&,const CaptureMetadata&);
struct Profile { double volume; Vec mag; double start=83, step=1; unsigned observations=0; std::vector<unsigned> hits; Vec m2; bool positioned=false; CaptureMetadata metadata{}; };
using GuidedProfiles=std::array<Profile,36>;
inline int guided_midi(unsigned i){constexpr int open[]={40,45,50,55,59,64};return i<36?open[i/6]+int(i%6):-1;}
GuidedProfiles load_guided(const std::string&, CaptureMetadata* metadata=nullptr);
Profile aggregate_guided(const GuidedProfiles&);
Profile aggregate_balanced(const GuidedProfiles&);
struct PositionQuality { unsigned observations=0; double repeatCoverage=0, relativeSpread=-1, measuredCoverage=0; };
struct QualityReport { std::array<PositionQuality,36> positions{}; unsigned recommended=0; };
QualityReport diagnose_guided(const GuidedProfiles&);
void accumulate(Profile&, const Profile&);
void validate_statistics(const Profile&);
double confidence(const Profile&, double frequency);
bool has_missing(const Profile&);
Profile load(const std::string& path);
struct IR { std::vector<float> h; int junction=-1; double error=0; };
enum class GainSafety { Reject, AutoTrim, Raw };
// Returns attenuation in dB. Raw is for offline numerical comparison only.
double apply_gain_safety(IR&, GainSafety);
IR generate(const Profile&,const Profile&,double rate,bool reference,double limit,bool profileGain,double morph=1.0,bool reliable=false,bool regularized=false,double floorDb=-40);
}
