#include "convolution.hpp"
#include <chrono>
#include <random>
#include <vector>
#include <iostream>
#include <iomanip>
#include <algorithm>
using namespace resomatcha::rt;
using Clock=std::chrono::steady_clock;
struct Direct{std::array<float,N*2> hist{};unsigned pos=0;void push(float x){pos=(pos-1)&(N-1);hist[pos]=hist[pos+N]=x;}float sample(const std::vector<float>& h){float y=0;for(unsigned i=0;i<h.size();i++)y+=hist[pos+i]*h[i];return y;}};
int main(){std::mt19937 r(42);std::uniform_real_distribution<float>d(-.1,.1);constexpr unsigned frames=64,blocks=3000;std::vector<float>x(frames*blocks);for(auto&v:x)v=d(r);std::cout<<"taps,mode,dual,mean_us,p99_us,max_us,checksum\n";for(unsigned n:{512,1024,2048,8192}){std::vector<float>h(n),h2(n);for(auto&v:h)v=d(r)/std::sqrt(float(n));for(auto&v:h2)v=d(r)/std::sqrt(float(n));for(bool dual:{false,true})for(bool hybrid:{false,true}){Engine e;Bank a,b;a.prepare(h.data(),n,e.fft);b.prepare(h2.data(),n,e.fft);Direct z;std::vector<double>t;t.reserve(blocks);double sum=0;for(unsigned k=0;k<blocks;++k){auto start=Clock::now();for(unsigned j=0;j<frames;++j){float v=x[k*frames+j],y;if(hybrid){e.push(v);y=e.sample(a,0);if(dual)y+=e.sample(b,1);e.advance(a,0,dual?&b:nullptr);}else{z.push(v);y=z.sample(h);if(dual)y+=z.sample(h2);}sum+=y;}auto end=Clock::now();t.push_back(std::chrono::duration<double,std::micro>(end-start).count());}double mean=0;for(double v:t)mean+=v;mean/=t.size();std::sort(t.begin(),t.end());std::cout<<n<<','<<(hybrid?"hybrid":"direct")<<','<<dual<<','<<mean<<','<<t[blocks*99/100]<<','<<t.back()<<','<<std::setprecision(10)<<sum<<'\n';}}}
