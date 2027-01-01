#pragma once
#include <array>
#include <cstddef>
namespace resomatcha {
// Preset IDs are persistent LV2 values; never renumber.
struct Instrument { const char* label; unsigned strings, frets, start; std::array<int,7> open;
 constexpr unsigned count() const {return strings*frets;}
 constexpr int midi(unsigned i) const {return i<count()?open[i/frets]+int(i%frets):-1;}
 constexpr unsigned string(unsigned i) const {return i<count()?strings-i/frets:0;}
 constexpr int fret(unsigned i) const {return i<count()?int(i%frets):-1;}
 constexpr bool bass() const {return strings<=5;}
 constexpr unsigned unique() const {bool seen[128]{};unsigned n=0;for(unsigned i=0;i<count();++i)if(!seen[midi(i)]){seen[midi(i)]=true;++n;}return n;}
};
inline constexpr std::array<Instrument,12> instruments{{
 {"Guitar 6 Standard",6,6,83,{40,45,50,55,59,64}},
 {"Guitar 6 Half Step Down",6,6,65,{39,44,49,54,58,63}},
 {"Guitar 6 Drop D",6,6,65,{38,45,50,55,59,64}},
 {"Guitar 7 Standard",7,6,50,{35,40,45,50,55,59,64}},
 {"Guitar 7 Half Step Down",7,6,50,{34,39,44,49,54,58,63}},
 {"Bass 4 Standard",4,9,30,{28,33,38,43}},
 {"Bass 4 Half Step Down",4,9,30,{27,32,37,42}},
 {"Bass 5 Standard",5,9,20,{23,28,33,38,43}},
 {"Bass 5 Half Step Down",5,9,20,{22,27,32,37,42}},
 {"Bass 4 Drop D",4,9,30,{26,33,38,43}},
 {"Guitar 6 Drop C#",6,6,65,{37,44,49,54,58,63}},
 {"Bass 4 Drop C#",4,9,20,{25,32,37,42}}
}};
inline constexpr unsigned maxPositions=45;
}
