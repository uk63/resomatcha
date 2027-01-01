#pragma once
#include <cmath>
#include <cstdint>
#if defined(__SSE2__)
#include <xmmintrin.h>
#endif
namespace resomatcha::rt {
// Reject corrupt samples before they enter the FIR history. Not a limiter.
inline constexpr float maxInput = 64.f;
inline bool invalid_input(float x) noexcept { return !std::isfinite(x) || std::abs(x)>maxInput; }
inline float quiet_input(float x) noexcept { return std::abs(x)<1.e-30f ? 0.f : x; }
inline float finite_output(float x) noexcept { return std::isfinite(x)?quiet_input(x):0.f; }
// Thread-local FP control, scoped to audio processing; restore host settings.
class ScopedDenormals {
#if defined(__SSE2__)
 unsigned old_;
#elif defined(__aarch64__)
 std::uint64_t old_;
#endif
public:
 ScopedDenormals() noexcept {
#if defined(__SSE2__)
  old_=_mm_getcsr(); _mm_setcsr(old_|(1u<<15));
#elif defined(__aarch64__)
  asm volatile("mrs %0, fpcr" : "=r"(old_));
  const auto value=old_|(std::uint64_t{1}<<24);
  asm volatile("msr fpcr, %0\n\tisb" :: "r"(value) : "memory");
#endif
 }
 ~ScopedDenormals() noexcept {
#if defined(__SSE2__)
  _mm_setcsr(old_);
#elif defined(__aarch64__)
  asm volatile("msr fpcr, %0\n\tisb" :: "r"(old_) : "memory");
#endif
 }
 ScopedDenormals(const ScopedDenormals&)=delete;
 ScopedDenormals& operator=(const ScopedDenormals&)=delete;
};
}
