#include "core.hpp"
#include "response.hpp"
#include <cassert>
#include <iostream>
#include <cmath>
#include <stdexcept>
int main(){
 resomatcha::Profile s{.1,resomatcha::Vec(23918,1)},t{.2,resomatcha::Vec(23918,4)};
 for(bool ref:{false,true})for(double rate:{44100.,48000.}){if(ref&&rate!=48000)continue;
  auto full=resomatcha::generate(s,t,rate,ref,12,true), old=resomatcha::generate(s,t,rate,ref,12,true,1);
  assert(full.h==old.h);
  auto zero=resomatcha::generate(s,t,rate,ref,12,true,0);assert(zero.h.size()==1&&zero.h[0]==1);
  auto half=resomatcha::generate(s,t,rate,ref,12,true,.5);
  auto a=resomatcha::response::measure(full.h.data(),full.h.size(),rate),b=resomatcha::response::measure(half.h.data(),half.h.size(),rate);
  // Constant 4x spectral ratio and 2x profile gain => 8x at full, sqrt(8) at half.
  unsigned i=0;while(resomatcha::response::frequency(i)<200)++i;
  assert(std::abs(std::abs(a[i])-8)<.08);assert(std::abs(std::abs(b[i])-std::sqrt(8.))<.04);
  auto mix=resomatcha::response::plot(a,.5,1);assert(std::abs(mix[i+4]-std::abs(.5+.5*a[i]))<1e-6);
  auto bypass=resomatcha::response::plot(a,0,1);for(unsigned k=4;k<bypass.size();++k)assert(bypass[k]==1);
  std::cout<<(ref?"reference":"enhanced")<<' '<<rate<<" full="<<std::abs(a[i])<<" half="<<std::abs(b[i])<<" taps="<<half.h.size()<<'\n';
 }
 bool rejected=false;try{resomatcha::generate(s,t,48000,false,12,false,-.1);}catch(const std::runtime_error&){rejected=true;}assert(rejected);
 // Validate complex response against closed form, including phase cancellation.
 float h[]={0,1};auto c=resomatcha::response::measure(h,2,48000);auto p=resomatcha::response::plot(c,.5,2);for(unsigned k=0;k<c.size();++k){double expected=2*std::abs(std::cos(3.14159265358979323846*resomatcha::response::frequency(k)/48000));assert(std::abs(p[k+4]-expected)<2e-7);}std::cout<<"Morph endpoints, profile gain, complex response PASS\n";
}
