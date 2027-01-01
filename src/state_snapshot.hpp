#pragma once
#include <array>
#include <atomic>
#include <cstddef>
namespace resomatcha::lv2 {
// Single audio-thread writer; bounded retries for concurrent State readers.
template<std::size_t N> class StateSnapshot {
 using Path=std::array<char,N>;
 std::array<std::atomic<char>,N> source{},target{};
 std::array<std::atomic<char>,65> sourceHash{},targetHash{};
 using Hash=std::array<char,65>;
 std::atomic<unsigned> revision{0};
 std::atomic<bool> valid{true};
public:
 void invalidate() noexcept {valid.store(false,std::memory_order_release);}
 bool ready() const noexcept {return valid.load(std::memory_order_acquire);}
 void publish(const Path& s,const Path& t,const Hash& sh,const Hash& th) noexcept {
  revision.fetch_add(1);for(std::size_t i=0;i<N;++i){source[i].store(s[i],std::memory_order_relaxed);target[i].store(t[i],std::memory_order_relaxed);}for(std::size_t i=0;i<65;++i){sourceHash[i].store(sh[i],std::memory_order_relaxed);targetHash[i].store(th[i],std::memory_order_relaxed);}revision.fetch_add(1);valid.store(true,std::memory_order_release);
 }
 bool read(Path& s,Path& t,Hash& sh,Hash& th) const noexcept {
  for(unsigned attempt=0;attempt<8;++attempt){if(!ready())return false;unsigned a=revision.load();if(a&1)continue;for(std::size_t i=0;i<N;++i){s[i]=source[i].load(std::memory_order_relaxed);t[i]=target[i].load(std::memory_order_relaxed);}for(std::size_t i=0;i<65;++i){sh[i]=sourceHash[i].load(std::memory_order_relaxed);th[i]=targetHash[i].load(std::memory_order_relaxed);}std::atomic_thread_fence(std::memory_order_acquire);if(a==revision.load()&&ready())return true;}return false;
 }
};
}
