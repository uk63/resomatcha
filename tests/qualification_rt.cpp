#include "convolution.hpp"
#include "audio_guard.hpp"
#include "rt_timing.hpp"
#include <algorithm>
#include <fstream>
#include <sys/resource.h>
#include <chrono>
#include <cmath>
#include <iomanip>
#include <iostream>
#include <random>
#include <string>
#include <vector>
using namespace resomatcha::rt;
using Clock=std::chrono::steady_clock;
int main(int argc,char** argv){
 unsigned blocks=3000;
 try { if(argc==2||argc==3){std::string s=argv[1];size_t end=0;auto n=std::stoul(s,&end);if(end!=s.size()||n<100||n>100000)return 2;blocks=unsigned(n);}else if(argc!=1)return 2; }catch(...){return 2;}
 std::ofstream events;
 if(argc==3){
  events.exceptions(std::ios::failbit|std::ios::badbit);
  events.open(argv[2]);
  events<<"rate,frames,taps,banks,block,fft,wall_us,cpu_us,minflt,majflt,voluntary,involuntary\n"<<std::setprecision(10);
 }
 std::mt19937 random(42);std::uniform_real_distribution<float> dist(-.1f,.1f);
 std::vector<float> x(128*blocks);for(auto& v:x)v=dist(random);
 std::cout<<"rate,frames,taps,banks,budget_us,"<<resomatcha::timing::fields<<",fft_blocks,fft_mean_cpu_us,nonfft_blocks,nonfft_mean_cpu_us,checksum\n"<<std::setprecision(10);
 for(unsigned rate:{44100u,48000u})for(unsigned frames:{32u,64u,128u})for(unsigned n:{512u,8192u})for(unsigned banks:{1u,2u}){
  Engine e;Bank a,b;std::vector<float> h(n),h2(n);for(auto&v:h)v=dist(random)/std::sqrt(float(n));for(auto&v:h2)v=dist(random)/std::sqrt(float(n));a.prepare(h.data(),n,e.fft);b.prepare(h2.data(),n,e.fft);
  resomatcha::timing::Stats stats;double sum=0,fftSum=0,nonfftSum=0;unsigned fftBlocks=0,nonfftBlocks=0;double budget=1e6*frames/rate;
  auto process=[&](unsigned k){ScopedDenormals guard;for(unsigned j=0;j<frames;++j){e.push(x[k*frames+j]);float y=e.sample(a,0);if(banks==2)y+=e.sample(b,1);e.advance(a,0,banks==2?&b:nullptr);sum+=y;}};
  stats.wall.reserve(blocks);stats.cpu.reserve(blocks);
  for(unsigned k=0;k<100;++k)process(k);sum=0;
  rusage before{},after{};
  if(argc==3 && getrusage(RUSAGE_SELF,&before))return 1;
  for(unsigned k=0;k<blocks;++k){bool fft=e.blockPos+frames>=B;auto x=resomatcha::timing::measure([&]{process(k);});stats.add(x,budget);if(fft){++fftBlocks;fftSum+=x.cpu;}else{++nonfftBlocks;nonfftSum+=x.cpu;}}
  // No logging or resource queries inside the measured loop. Counters cover
  // the complete condition, not the individual missed block.
  if(argc==3){
   if(getrusage(RUSAGE_SELF,&after))return 1;
   auto prefix=[&]{events<<rate<<','<<frames<<','<<n<<','<<banks<<',';};
   prefix();events<<"summary,,,,"<<after.ru_minflt-before.ru_minflt<<','<<after.ru_majflt-before.ru_majflt
                  <<','<<after.ru_nvcsw-before.ru_nvcsw<<','<<after.ru_nivcsw-before.ru_nivcsw<<'\n';
   for(unsigned k=0;k<blocks;++k)if(stats.wall[k]>budget||stats.cpu[k]>budget){
    prefix();events<<k<<','<<(((k+101)*frames)%B==0)<<','<<stats.wall[k]<<','<<stats.cpu[k]<<",,,,\n";
   }
  }
  if(!std::isfinite(sum))return 1;
  std::cout<<rate<<','<<frames<<','<<n<<','<<banks<<','<<budget<<',';stats.print();std::cout<<','<<fftBlocks<<','<<fftSum/std::max(1u,fftBlocks)<<','<<nonfftBlocks<<','<<nonfftSum/std::max(1u,nonfftBlocks)<<','<<sum<<'\n';
 }
}
