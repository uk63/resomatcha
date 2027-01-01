#pragma once
#include <algorithm>
#include <chrono>
#include <cmath>
#include <ctime>
#include <iostream>
#include <stdexcept>
#include <vector>
namespace resomatcha::timing {
using Clock=std::chrono::steady_clock;
inline double thread_us(){timespec ts{};if(clock_gettime(CLOCK_THREAD_CPUTIME_ID,&ts)!=0)throw std::runtime_error("thread CPU clock");return double(ts.tv_sec)*1e6+double(ts.tv_nsec)*1e-3;}
struct Sample {double wall,cpu;};
template<class Fn> Sample measure(Fn&& fn){const double c=thread_us();const auto t=Clock::now();fn();const auto end=Clock::now();return {std::chrono::duration<double,std::micro>(end-t).count(),thread_us()-c};}
struct Stats {
 std::vector<double> wall,cpu;unsigned misses=0,cpuMisses=0,wallOnly=0;double sum=0,cpuSum=0,gapMax=0;
 void add(Sample x,double budget){wall.push_back(x.wall);cpu.push_back(x.cpu);sum+=x.wall;cpuSum+=x.cpu;misses+=x.wall>budget;cpuMisses+=x.cpu>budget;wallOnly+=x.wall>budget&&x.cpu<=budget;gapMax=std::max(gapMax,x.wall-x.cpu);}
 void print(){if(wall.empty())throw std::runtime_error("empty timing group");std::sort(wall.begin(),wall.end());std::sort(cpu.begin(),cpu.end());auto q=[](const auto& v,double p){return v[size_t(std::ceil(p*v.size()))-1];};std::cout<<wall.size()<<','<<sum/wall.size()<<','<<q(wall,.99)<<','<<q(wall,.999)<<','<<wall.back()<<','<<misses<<','<<cpuSum/cpu.size()<<','<<q(cpu,.99)<<','<<q(cpu,.999)<<','<<cpu.back()<<','<<cpuMisses<<','<<wallOnly<<','<<gapMax;}
};
inline constexpr char fields[]="blocks,mean_us,p99_us,p999_us,max_us,over_budget,cpu_mean_us,cpu_p99_us,cpu_p999_us,cpu_max_us,cpu_over_budget,wall_only_over_budget,max_wall_minus_cpu_us";
}
