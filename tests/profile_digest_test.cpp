#include "profile_digest.hpp"
#include <cassert>
#include <filesystem>
#include <fstream>
#include <iostream>
int main(){char name[]="/tmp/resomatcha-digest-XXXXXX";int f=mkstemp(name);assert(f>=0);assert(write(f,"abc",3)==3);close(f);auto a=resomatcha::profile_digest(name);assert(std::string(a.data())=="ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"&&resomatcha::valid_digest(a));{std::ofstream o(name);o<<"abd";}assert(a!=resomatcha::profile_digest(name));unlink(name);bool rejected=false;try{resomatcha::profile_digest(name);}catch(...){rejected=true;}assert(rejected);std::cout<<"SHA-256 known vector and missing file PASS\n";}
