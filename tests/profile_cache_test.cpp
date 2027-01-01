#include "core.hpp"
#include "capture.hpp"
#include "profile_cache.hpp"
#include <cassert>
#include <chrono>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <unistd.h>
int main(){
 char tmp[]="/tmp/resomatcha-cache-XXXXXX";assert(mkdtemp(tmp));setenv("RESOMATCHA_CAPTURE_DIR",tmp,1);
 resomatcha::GuidedProfiles slots;for(unsigned i=0;i<36;i++){auto& s=slots[i];s.volume=.1;s.mag.assign(23918,1.+i*.01);s.observations=1;s.hits.assign(s.mag.size(),1);s.m2.assign(s.mag.size(),0);}
 auto single=slots[13];single.mag.assign(23918,2.);resomatcha::accumulate(slots[13],single);auto p=resomatcha::aggregate_guided(slots);assert(p.observations==37);auto f=resomatcha::save_capture(p,false,"cache",0,&slots);auto read=resomatcha::load_guided(f);assert(read[13].mag==slots[13].mag&&read[13].m2==slots[13].m2&&read[13].hits==slots[13].hits);
 resomatcha::ProfileCache c;auto t=std::chrono::steady_clock::now();auto first=c.get(f);assert(c.digest()==resomatcha::profile_digest(f.c_str()));auto t1=std::chrono::steady_clock::now();for(int i=0;i<1000;i++){const auto& a=c.get(f);assert(a.mag.data()==c.get(f).mag.data()&&a.observations==37);}auto t2=std::chrono::steady_clock::now();assert(c.loads()==1);assert(first.mag==p.mag&&first.m2==p.m2&&first.hits==p.hits);
 // Compare equal-generation results with and without cache.
 auto cached=resomatcha::generate(c.get(f),first,48000,false,12,false,.5,true);auto uncached=resomatcha::generate(resomatcha::load(f),first,48000,false,12,false,.5,true);assert(cached.h==uncached.h);
 // Realistic repeated worker generation: parse one positional source and target vs cache both.
 resomatcha::ProfileCache sc,tc;auto other=resomatcha::save_capture(first,false,"other",0,&slots);sc.get(f);tc.get(other);
 auto measure=[&](bool cache){auto begin=std::chrono::steady_clock::now();for(int i=1;i<=5;i++){double w=.1*i;auto h=cache?resomatcha::generate(sc.get(f),tc.get(other),48000,false,12,false,w,true):resomatcha::generate(resomatcha::load(f),resomatcha::load(other),48000,false,12,false,w,true);assert(h.h.size()>0);}return std::chrono::duration<double,std::milli>(std::chrono::steady_clock::now()-begin).count()/5;};
 double cold=measure(false),warm=measure(true);assert(sc.loads()==1&&tc.loads()==1);std::cout<<"two positional profiles, repeated morph generation only: uncached ms="<<cold<<"; cached ms="<<warm<<"\n";
 c.get(other);assert(c.loads()==2&&c.digest()==resomatcha::profile_digest(other.c_str()));c.get(f);assert(c.loads()==3);
 std::filesystem::rename(other,f);c.get(f);assert(c.loads()==4);{std::ofstream out(f,std::ios::trunc);out<<"invalid";}try{c.get(f);assert(false);}catch(const std::runtime_error&){}std::filesystem::remove(f);try{c.get(f);assert(false);}catch(const std::runtime_error&){}

 // Phase 5.8.4 (4.2): size limit (>64 MiB), empty file, non-regular path, huge single token, oversized metadata header.
 auto expect_throw=[](auto&& fn){bool threw=false;try{fn();}catch(const std::runtime_error&){threw=true;}assert(threw);};
 {
  std::string emptyPath=std::string(tmp)+"/empty.gtprofile";
  {std::ofstream out(emptyPath);}
  expect_throw([&]{c.get(emptyPath);});
  expect_throw([&]{resomatcha::load(emptyPath);});

  // Non-regular path (directory).
  expect_throw([&]{c.get(tmp);});
  expect_throw([&]{resomatcha::load(tmp);});

  // Sparse file strictly larger than 64 MiB (kMaxProfileBytes + 1).
  std::string hugePath=std::string(tmp)+"/huge.gtprofile";
  {std::ofstream out(hugePath);out<<"GTP1 83 1 0.1\n1 2 3 4\n";}
  assert(truncate(hugePath.c_str(),off_t(resomatcha::kMaxProfileBytes+1))==0);
  expect_throw([&]{c.get(hugePath);});
  expect_throw([&]{resomatcha::load(hugePath);});
  expect_throw([&]{resomatcha::profile_digest(hugePath.c_str());});
  std::filesystem::remove(hugePath);

  // Oversized single token (100 KiB with no whitespace) must be rejected cleanly.
  std::string bigTokPath=std::string(tmp)+"/bigtok.gtprofile";
  {std::ofstream out(bigTokPath);out<<std::string(100*1024,'A');}
  expect_throw([&]{c.get(bigTokPath);});
  expect_throw([&]{resomatcha::load(bigTokPath);});

  // Oversized GTM1 metadata header line (>256 bytes) must be rejected cleanly, while 256 bytes (LF & CRLF) succeed.
  std::string bigHdrPath=std::string(tmp)+"/bighdr.gtprofile";
  {std::ofstream out(bigHdrPath);out<<"GTM1 "<<std::string(10*1024,'1')<<"\nGTP1 83 1 0.1\n1 2 3 4\n";}
  expect_throw([&]{c.get(bigHdrPath);});
  expect_throw([&]{resomatcha::load(bigHdrPath);});

  const std::string hdrPrefix="GTM1 2 0 1 48000 0";
  const std::string validBody="GTP1 83 1 0.1\n1 2 3 4\n";
  for(const char* eol : {"\n", "\r\n"}){
   std::string okHdr=std::string(tmp)+"/hdr256.gtprofile";
   {std::ofstream out(okHdr,std::ios::binary|std::ios::trunc);out<<hdrPrefix<<std::string(resomatcha::kMaxMetadataLineBytes-hdrPrefix.size(),' ')<<eol<<validBody;}
   auto lp=resomatcha::load(okHdr);
   assert(lp.metadata.method==2 && lp.mag.size()==4);
   std::string badHdr=std::string(tmp)+"/hdr257.gtprofile";
   {std::ofstream out(badHdr,std::ios::binary|std::ios::trunc);out<<hdrPrefix<<std::string(resomatcha::kMaxMetadataLineBytes+1-hdrPrefix.size(),' ')<<eol<<validBody;}
   expect_throw([&]{resomatcha::load(badHdr);});
  }

  // Underflow 1e-999 rejected, subnormal 5e-324 & true zeros accepted.
  {
   std::string ufPath=std::string(tmp)+"/underflow.gtprofile";
   {std::ofstream out(ufPath,std::ios::binary|std::ios::trunc);out<<"GTP1 83 1 0.1\n1e-999 2 3 4\n";}
   expect_throw([&]{resomatcha::load(ufPath);});
   std::string okZero=std::string(tmp)+"/zeros.gtprofile";
   {std::ofstream out(okZero,std::ios::binary|std::ios::trunc);out<<"GTP1 83 1 0.1\n0 0.0 -0.0 0e-999 5e-324 1\n";}
   auto zp=resomatcha::load(okZero);
   assert(zp.mag.size()==6 && zp.mag[0]==0.0 && zp.mag[4]>0.0);
  }
 }

 // Phase 5.8.4 (4.3): pin mismatch MUST invalidate cache so a subsequent unpinned
 // request reloads fresh bytes instead of reusing stale cached content/digest.
 {
  std::string pinPath=std::string(tmp)+"/pin-invalidation.gtprofile";
  auto write_v=[&](char digit){
   std::ofstream out(pinPath,std::ios::binary|std::ios::trunc);
   out<<"GTP1 83 1 0.1\n"<<digit<<"\n2\n3\n4\n";
   assert(out);
  };
  write_v('1');
  resomatcha::ProfileCache pc;
  auto p1=pc.get(pinPath);
  auto d1=pc.digest();
  assert(p1.mag[0]==1.0 && pc.loads()==1);
  // Overwrite in-place with same byte size.
  write_v('9');
  auto d2=resomatcha::profile_digest(pinPath.c_str());
  assert(d2!=d1);
  // matches_pin returns false AND invalidates cache.
  assert(!pc.matches_pin(pinPath,d1));
  const auto& reloaded1=pc.get(pinPath);
  assert(reloaded1.mag[0]==9.0 && pc.digest()==d2 && pc.loads()==2);

  // Also test get() with pin mismatch directly on warm cache entry (preserving exact stamp).
  struct stat stBefore{};
  assert(stat(pinPath.c_str(),&stBefore)==0);
  write_v('5');
  auto d3=resomatcha::profile_digest(pinPath.c_str());
  assert(d3!=d2);
  // Even if mtime were unchanged, pinned get() fails and invalidates cache.
  expect_throw([&]{pc.get(pinPath,false,d2);});
  const auto& reloaded2=pc.get(pinPath);
  assert(reloaded2.mag[0]==5.0 && pc.digest()==d3 && pc.loads()==3);
 }

 std::cout<<"GTP4 roundtrip, exact IR, 1000 cache hits, path switch, inode replacement, corruption, size bounds, pin invalidation and deletion PASS\n"<<"cold load ms="<<std::chrono::duration<double,std::milli>(t1-t).count()<<"; two warm lookups + assertion us="<<std::chrono::duration<double,std::micro>(t2-t1).count()/1000<<"\n";std::filesystem::remove_all(tmp);
}
