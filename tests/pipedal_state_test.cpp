#include "lv2_api.hpp"
#include "profile_digest.hpp"
#include <dlfcn.h>
#include <array>
#include <cassert>
#include <cmath>
#include <cstdlib>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <map>
#include <sstream>
#include <string>
#include <vector>

namespace {

struct StoredItem {
    std::string data;
    uint32_t type = 0;
    uint32_t flags = 0;
};

struct PiPedalHost {
    std::map<std::string, uint32_t> ids;
    std::map<uint32_t, StoredItem> state;
    std::filesystem::path baseDir;
    bool forbidEmptyAbsolutePath = true;
    LV2_Handle instance = nullptr;
    const LV2_Worker_Interface* worker = nullptr;
    std::vector<char> job, reply;

    static uint32_t map(void* h, const char* s) {
        auto& m = static_cast<PiPedalHost*>(h)->ids;
        auto [it, inserted] = m.emplace(s, static_cast<uint32_t>(m.size() + 1));
        return it->second;
    }

    static LV2_Worker_Status schedule(void* h, uint32_t n, const void* d) {
        auto& v = static_cast<PiPedalHost*>(h)->job;
        v.assign(static_cast<const char*>(d), static_cast<const char*>(d) + n);
        return LV2_WORKER_SUCCESS;
    }

    static LV2_Worker_Status respond(void* h, uint32_t n, const void* d) {
        auto& v = static_cast<PiPedalHost*>(h)->reply;
        v.assign(static_cast<const char*>(d), static_cast<const char*>(d) + n);
        return LV2_WORKER_SUCCESS;
    }

    void finish() {
        if (job.empty()) return;
        auto j = std::move(job);
        job.clear();
        assert(worker->work(instance, respond, this, static_cast<uint32_t>(j.size()), j.data()) == LV2_WORKER_SUCCESS);
        assert(worker->work_response(instance, static_cast<uint32_t>(reply.size()), reply.data()) == LV2_WORKER_SUCCESS);
        reply.clear();
    }

    static LV2_State_Status store(LV2_State_Handle h, uint32_t k, const void* v, size_t n, uint32_t type, uint32_t flags) {
        auto& host = *static_cast<PiPedalHost*>(h);
        host.state[k] = StoredItem{std::string(static_cast<const char*>(v), n), type, flags};
        return LV2_STATE_SUCCESS;
    }

    static const void* retrieve(LV2_State_Handle h, uint32_t k, size_t* n, uint32_t* t, uint32_t* f) {
        auto& host = *static_cast<PiPedalHost*>(h);
        auto it = host.state.find(k);
        if (it == host.state.end()) return nullptr;
        *n = it->second.data.size();
        *t = it->second.type;
        *f = it->second.flags;
        return it->second.data.data();
    }

    static char* abstract_path(void* h, const char* abs) {
        auto& host = *static_cast<PiPedalHost*>(h);
        std::filesystem::path p(abs);
        auto rel = std::filesystem::relative(p, host.baseDir);
        return strdup(rel.string().c_str());
    }

    static char* absolute_path(void* h, const char* rel) {
        auto& host = *static_cast<PiPedalHost*>(h);
        if (host.forbidEmptyAbsolutePath && (!rel || !rel[0])) {
            return nullptr;
        }
        auto abs = host.baseDir / rel;
        return strdup(abs.string().c_str());
    }

    static void free_path(void*, char* s) { std::free(s); }
};

void check_ttl_declarations(const std::filesystem::path& ttlPath) {
    std::ifstream in(ttlPath);
    assert(in.is_open());
    std::ostringstream ss;
    ss << in.rdbuf();
    const std::string ttl = ss.str();
    assert(ttl.find("lv2:requiredFeature") != std::string::npos);
    assert(ttl.find("state:mapPath") != std::string::npos);
    assert(ttl.find("lv2:optionalFeature") != std::string::npos);
    assert(ttl.find("state:freePath") != std::string::npos);
    assert(ttl.find("state:interface") != std::string::npos);
}

} // namespace

int main(int argc, char** argv) {
    assert(argc == 3);
    check_ttl_declarations(argv[2]);

    void* lib = dlopen(argv[1], RTLD_NOW);
    if (!lib) {
        std::cerr << dlerror() << '\n';
        return 1;
    }
    auto getDesc = reinterpret_cast<const LV2_Descriptor* (*)(uint32_t)>(dlsym(lib, "lv2_descriptor"));
    assert(getDesc);
    const LV2_Descriptor* desc = getDesc(0);
    assert(desc);

    char dirTmpl[] = "/tmp/resomatcha-pipedal-state-XXXXXX";
    assert(mkdtemp(dirTmpl));
    std::filesystem::path tmpRoot(dirTmpl);
    std::filesystem::path profileDir = tmpRoot / "ResoMatcha";
    std::filesystem::create_directories(profileDir);

    const std::string srcFile = (profileDir / "flat.gtprofile").string();
    const std::string dstFile = (profileDir / "synthetic-resonance.gtprofile").string();
    for (const auto& file : {srcFile, dstFile}) {
        std::ofstream o(file);
        o << "GTP1 83 1 0.1\n";
        for (int i = 83; i <= 24000; ++i) o << (file == srcFile ? 1 : 2) << '\n';
    }

    PiPedalHost host;
    host.baseDir = tmpRoot;
    LV2_URID_Map uridMap{&host, PiPedalHost::map};
    LV2_Worker_Schedule workerSched{&host, PiPedalHost::schedule};
    LV2_State_Map_Path mapPath{&host, PiPedalHost::abstract_path, PiPedalHost::absolute_path};
    LV2_State_Free_Path freePath{&host, PiPedalHost::free_path};

    LV2_Feature fMap{"http://lv2plug.in/ns/ext/urid#map", &uridMap};
    LV2_Feature fWork{"http://lv2plug.in/ns/ext/worker#schedule", &workerSched};
    LV2_Feature fMapPath{"http://lv2plug.in/ns/ext/state#mapPath", &mapPath};
    LV2_Feature fFreePath{"http://lv2plug.in/ns/ext/state#freePath", &freePath};
    const LV2_Feature* features[] = {&fMap, &fWork, &fMapPath, &fFreePath, nullptr};
    const LV2_Feature* featuresNoMapPath[] = {&fMap, &fWork, &fFreePath, nullptr};

    host.instance = desc->instantiate(desc, 48000.0, ".", features);
    assert(host.instance);
    host.worker = static_cast<const LV2_Worker_Interface*>(desc->extension_data("http://lv2plug.in/ns/ext/worker#interface"));
    const auto* state = static_cast<const LV2_State_Interface*>(desc->extension_data("http://lv2plug.in/ns/ext/state#interface"));
    assert(host.worker && state);

    std::array<float, 64> in{}, out{};
    float controls[9] = {1.f, 100.f, 0.f, 0.f, 0.f, 12.f, 0.f, 0.f, 0.f};
    float mixMode = 0.f, morphApplied = -1.f;
    alignas(8) std::array<unsigned char, 4096> control{}, notify{};

    auto id = [&](const char* s) { return PiPedalHost::map(&host, s); };
    auto put32 = [](auto& buf, unsigned off, uint32_t v) { std::memcpy(buf.data() + off, &v, 4); };
    auto read32 = [&](unsigned off) { uint32_t v = 0; std::memcpy(&v, notify.data() + off, 4); return v; };

    auto emptyControl = [&]() {
        control.fill(0);
        put32(control, 0, 8);
        put32(control, 4, id("http://lv2plug.in/ns/ext/atom#Sequence"));
    };

    auto sendSet = [&](const char* propUri, const char* typeUri, const char* payload, uint32_t payloadSize) {
        emptyControl();
        const unsigned off = 16;
        // Match lv2_atom_forge_pop(): object and sequence sizes end at the unpadded payload.
        const uint32_t body = 48u + payloadSize;
        put32(control, 0, 8u + 16u + body);
        put32(control, off + 8, body);
        put32(control, off + 12, id("http://lv2plug.in/ns/ext/atom#Object"));
        put32(control, off + 20, id("http://lv2plug.in/ns/ext/patch#Set"));
        put32(control, off + 24, id("http://lv2plug.in/ns/ext/patch#property"));
        put32(control, off + 32, 4);
        put32(control, off + 36, id("http://lv2plug.in/ns/ext/atom#URID"));
        put32(control, off + 40, id(propUri));
        put32(control, off + 48, id("http://lv2plug.in/ns/ext/patch#value"));
        put32(control, off + 56, payloadSize);
        put32(control, off + 60, id(typeUri));
        if (payloadSize && payload) std::memcpy(control.data() + off + 64, payload, payloadSize);
    };

    auto sendGet = [&](const char* propUri) {
        emptyControl();
        const unsigned off = 16;
        if (propUri) {
            // Unpadded object size: 8 (object body) + 16 (property header) + 4 (URID) = 28.
            const uint32_t body = 28;
            put32(control, 0, 8u + 16u + body);
            put32(control, off + 8, body);
            put32(control, off + 12, id("http://lv2plug.in/ns/ext/atom#Object"));
            put32(control, off + 20, id("http://lv2plug.in/ns/ext/patch#Get"));
            put32(control, off + 24, id("http://lv2plug.in/ns/ext/patch#property"));
            put32(control, off + 32, 4);
            put32(control, off + 36, id("http://lv2plug.in/ns/ext/atom#URID"));
            put32(control, off + 40, id(propUri));
        } else {
            const uint32_t body = 8;
            put32(control, 0, 8u + 16u + body);
            put32(control, off + 8, body);
            put32(control, off + 12, id("http://lv2plug.in/ns/ext/atom#Object"));
            put32(control, off + 20, id("http://lv2plug.in/ns/ext/patch#Get"));
        }
    };

    auto parseNotifyPaths = [&]() {
        std::map<uint32_t, std::string> got;
        const uint32_t total = read32(0);
        for (unsigned off = 16; off + 16 <= 8 + total;) {
            const uint32_t body = read32(off + 8);
            const uint32_t objType = read32(off + 20);
            if (objType == id("http://lv2plug.in/ns/ext/patch#Set") && body >= 48) {
                const uint32_t propKey = read32(off + 40);
                const uint32_t valSize = read32(off + 56);
                const uint32_t valType = read32(off + 60);
                if ((propKey == id("urn:resomatcha:sourceProfile") || propKey == id("urn:resomatcha:targetProfile")) &&
                    valType == id("http://lv2plug.in/ns/ext/atom#Path") && valSize > 0) {
                    const char* s = reinterpret_cast<const char*>(notify.data() + off + 64);
                    got[propKey] = std::string(s, strnlen(s, valSize));
                }
            }
            off += 16 + ((body + 7u) & ~7u);
        }
        return got;
    };

    desc->connect_port(host.instance, 0, in.data());
    desc->connect_port(host.instance, 1, out.data());
    desc->connect_port(host.instance, 2, control.data());
    desc->connect_port(host.instance, 3, notify.data());
    desc->connect_port(host.instance, 4, &controls[0]);
    desc->connect_port(host.instance, 5, &controls[1]);
    desc->connect_port(host.instance, 6, &controls[2]);
    desc->connect_port(host.instance, 7, &mixMode);
    desc->connect_port(host.instance, 8, &controls[3]);
    desc->connect_port(host.instance, 9, &controls[4]);
    desc->connect_port(host.instance, 10, &controls[5]);
    desc->connect_port(host.instance, 16, &controls[6]);
    desc->connect_port(host.instance, 17, &controls[7]);
    desc->connect_port(host.instance, 18, &controls[8]);
    desc->connect_port(host.instance, 20, &morphApplied);
    desc->activate(host.instance);

    auto runBlock = [&]() {
        put32(notify, 0, 4088);
        desc->run(host.instance, 64);
        emptyControl();
    };
    auto settle = [&]() {
        for (int i = 0; i < 40; ++i) {
            runBlock();
            host.finish();
        }
    };

    const uint32_t srcKey = id("urn:resomatcha:sourceProfile");
    const uint32_t dstKey = id("urn:resomatcha:targetProfile");
    const uint32_t srcHashKey = id("urn:resomatcha:sourceSHA256");
    const uint32_t dstHashKey = id("urn:resomatcha:targetSHA256");
    const uint32_t pathType = id("http://lv2plug.in/ns/ext/atom#Path");
    const uint32_t stringType = id("http://lv2plug.in/ns/ext/atom#String");

    // 1. Load both profiles (including PiPedal's double-NUL strlen+2 atom:Path encoding)
    //    and verify embedded NULs are rejected, save() fails without state:mapPath, and succeeds with it.
    std::string srcDoubleNul = srcFile;
    srcDoubleNul.push_back('\0');
    srcDoubleNul.push_back('\0');
    std::string dstDoubleNul = dstFile;
    dstDoubleNul.push_back('\0');
    dstDoubleNul.push_back('\0');
    sendSet("urn:resomatcha:sourceProfile", "http://lv2plug.in/ns/ext/atom#Path", srcDoubleNul.data(), static_cast<uint32_t>(srcDoubleNul.size()));
    settle();
    sendSet("urn:resomatcha:targetProfile", "http://lv2plug.in/ns/ext/atom#Path", dstDoubleNul.data(), static_cast<uint32_t>(dstDoubleNul.size()));
    settle();
    assert(controls[7] == 2.f);

    // Embedded NUL inside a path must still be rejected without clobbering the loaded profile.
    std::string embeddedNul = srcFile;
    embeddedNul.push_back('\0');
    embeddedNul += "extra";
    embeddedNul.push_back('\0');
    sendSet("urn:resomatcha:sourceProfile", "http://lv2plug.in/ns/ext/atom#Path", embeddedNul.data(), static_cast<uint32_t>(embeddedNul.size()));
    settle();
    assert(controls[7] == 2.f);

    host.state.clear();
    assert(state->save(host.instance, PiPedalHost::store, &host, 0, featuresNoMapPath) == LV2_STATE_ERR_NO_FEATURE);
    assert(host.state.empty());

    assert(state->save(host.instance, PiPedalHost::store, &host, 0, features) == LV2_STATE_SUCCESS);
    assert(host.state.size() == 4);
    assert(host.state[srcKey].type == pathType);
    assert(host.state[dstKey].type == pathType);
    assert(host.state[srcHashKey].type == stringType && host.state[srcHashKey].data.size() == 65);
    assert(host.state[dstHashKey].type == stringType && host.state[dstHashKey].data.size() == 65);
    assert(std::string(host.state[srcKey].data.c_str()) == "ResoMatcha/flat.gtprofile");
    assert(std::string(host.state[dstKey].data.c_str()) == "ResoMatcha/synthetic-resonance.gtprofile");

    // 2. Non-path DSP control tweaks (e.g. max_correction, mix_mode) must not break save() mid-transition.
    controls[5] = 18.f;
    mixMode = 1.f;
    controls[1] = 60.f;
    runBlock();
    {
        PiPedalHost midControlSave;
        midControlSave.baseDir = tmpRoot;
        assert(state->save(host.instance, PiPedalHost::store, &midControlSave, 0, features) == LV2_STATE_SUCCESS);
        assert(midControlSave.state.size() == 4);
    }
    settle();
    assert(controls[7] == 2.f);

    // 3. PiPedal JSON round-trip simulation:
    //    - atom:String SHA-256 returned as 64 bytes (no NUL counted in size)
    //    - atom:Path returned without NUL counted in size
    auto pipedalState = host.state;
    pipedalState[srcKey].data.pop_back();
    pipedalState[dstKey].data.pop_back();
    pipedalState[srcHashKey].data.pop_back();
    pipedalState[dstHashKey].data.pop_back();
    assert(pipedalState[srcHashKey].data.size() == 64);
    assert(pipedalState[dstHashKey].data.size() == 64);

    // Restore into a fresh plugin instance and verify patch:Get immediately reflects restored paths.
    PiPedalHost restoredHost;
    restoredHost.baseDir = tmpRoot;
    restoredHost.ids = host.ids;
    restoredHost.state = pipedalState;
    LV2_URID_Map uridMap2{&restoredHost, PiPedalHost::map};
    LV2_Worker_Schedule workerSched2{&restoredHost, PiPedalHost::schedule};
    LV2_State_Map_Path mapPath2{&restoredHost, PiPedalHost::abstract_path, PiPedalHost::absolute_path};
    LV2_State_Free_Path freePath2{&restoredHost, PiPedalHost::free_path};
    LV2_Feature fMap2{"http://lv2plug.in/ns/ext/urid#map", &uridMap2};
    LV2_Feature fWork2{"http://lv2plug.in/ns/ext/worker#schedule", &workerSched2};
    LV2_Feature fMapPath2{"http://lv2plug.in/ns/ext/state#mapPath", &mapPath2};
    LV2_Feature fFreePath2{"http://lv2plug.in/ns/ext/state#freePath", &freePath2};
    const LV2_Feature* features2[] = {&fMap2, &fWork2, &fMapPath2, &fFreePath2, nullptr};

    restoredHost.instance = desc->instantiate(desc, 48000.0, ".", features2);
    assert(restoredHost.instance);
    restoredHost.worker = host.worker;
    float controls2[9] = {1.f, 100.f, 0.f, 0.f, 0.f, 12.f, 0.f, 0.f, 0.f};
    desc->connect_port(restoredHost.instance, 0, in.data());
    desc->connect_port(restoredHost.instance, 1, out.data());
    desc->connect_port(restoredHost.instance, 2, control.data());
    desc->connect_port(restoredHost.instance, 3, notify.data());
    desc->connect_port(restoredHost.instance, 4, &controls2[0]);
    desc->connect_port(restoredHost.instance, 5, &controls2[1]);
    desc->connect_port(restoredHost.instance, 6, &controls2[2]);
    desc->connect_port(restoredHost.instance, 8, &controls2[3]);
    desc->connect_port(restoredHost.instance, 9, &controls2[4]);
    desc->connect_port(restoredHost.instance, 10, &controls2[5]);
    desc->connect_port(restoredHost.instance, 16, &controls2[6]);
    desc->connect_port(restoredHost.instance, 17, &controls2[7]);
    desc->connect_port(restoredHost.instance, 18, &controls2[8]);
    desc->activate(restoredHost.instance);

    assert(state->restore(restoredHost.instance, PiPedalHost::retrieve, &restoredHost, 0, features2) == LV2_STATE_SUCCESS);

    // Immediately call patch:Get and confirm both restored paths are emitted.
    sendGet(nullptr);
    put32(notify, 0, 4088);
    desc->run(restoredHost.instance, 64);
    emptyControl();
    auto got = parseNotifyPaths();
    assert(got.at(srcKey) == srcFile);
    assert(got.at(dstKey) == dstFile);

    for (int i = 0; i < 40; ++i) {
        put32(notify, 0, 4088);
        desc->run(restoredHost.instance, 64);
        emptyControl();
        restoredHost.finish();
    }
    assert(controls2[7] == 2.f);

    // 4. Reject invalid 63-byte / 66-byte / non-hex SHA-256 digests on restore().
    {
        auto bad = pipedalState;
        bad[srcHashKey].data.pop_back(); // 63 bytes
        restoredHost.state = bad;
        assert(state->restore(restoredHost.instance, PiPedalHost::retrieve, &restoredHost, 0, features2) == LV2_STATE_ERR_BAD_TYPE);

        bad = pipedalState;
        bad[srcHashKey].data.push_back('a'); // 65 bytes non-NUL
        restoredHost.state = bad;
        assert(state->restore(restoredHost.instance, PiPedalHost::retrieve, &restoredHost, 0, features2) == LV2_STATE_ERR_BAD_TYPE);

        bad = pipedalState;
        bad[srcHashKey].data[0] = 'z'; // invalid hex
        restoredHost.state = bad;
        assert(state->restore(restoredHost.instance, PiPedalHost::retrieve, &restoredHost, 0, features2) == LV2_STATE_ERR_BAD_TYPE);
    }

    // 5. Empty path stored as atom:String (both 0-byte and 1-byte NUL) in restore(),
    //    matching PiPedal / TooB Cab IR behavior, without calling absolute_path("").
    {
        auto partial = pipedalState;
        partial[dstKey] = StoredItem{std::string(1, '\0'), stringType, 3};
        partial.erase(dstHashKey);
        restoredHost.state = partial;
        assert(state->restore(restoredHost.instance, PiPedalHost::retrieve, &restoredHost, 0, features2) == LV2_STATE_SUCCESS);

        sendGet(nullptr);
        put32(notify, 0, 4088);
        desc->run(restoredHost.instance, 64);
        emptyControl();
        got = parseNotifyPaths();
        assert(got.at(srcKey) == srcFile);
        assert(got.at(dstKey).empty());

        partial[dstKey] = StoredItem{std::string(), stringType, 3}; // 0-byte empty string
        restoredHost.state = partial;
        assert(state->restore(restoredHost.instance, PiPedalHost::retrieve, &restoredHost, 0, features2) == LV2_STATE_SUCCESS);

        // Non-empty atom:String for a path property must still be rejected.
        partial[dstKey] = StoredItem{"ResoMatcha/synthetic-resonance.gtprofile", stringType, 3};
        restoredHost.state = partial;
        assert(state->restore(restoredHost.instance, PiPedalHost::retrieve, &restoredHost, 0, features2) == LV2_STATE_ERR_BAD_TYPE);
    }

    // 6. Clearing a path via patch:Set with empty atom:String (1-byte NUL and 0-byte),
    //    while rejecting non-empty atom:String.
    sendSet("urn:resomatcha:targetProfile", "http://lv2plug.in/ns/ext/atom#String", "", 1);
    settle();
    sendGet("urn:resomatcha:targetProfile");
    runBlock();
    got = parseNotifyPaths();
    assert(got.at(srcKey) == srcFile);
    assert(got.at(dstKey).empty());

    // Non-empty atom:String must be ignored (target stays empty).
    sendSet("urn:resomatcha:targetProfile", "http://lv2plug.in/ns/ext/atom#String", dstFile.c_str(), static_cast<uint32_t>(dstFile.size() + 1));
    settle();
    sendGet("urn:resomatcha:targetProfile");
    runBlock();
    got = parseNotifyPaths();
    assert(got.at(dstKey).empty());

    // Set target back as atom:Path, then clear via 0-byte atom:String.
    sendSet("urn:resomatcha:targetProfile", "http://lv2plug.in/ns/ext/atom#Path", dstFile.c_str(), static_cast<uint32_t>(dstFile.size() + 1));
    settle();
    sendSet("urn:resomatcha:targetProfile", "http://lv2plug.in/ns/ext/atom#String", nullptr, 0);
    settle();
    sendGet("urn:resomatcha:targetProfile");
    runBlock();
    got = parseNotifyPaths();
    assert(got.at(dstKey).empty());

    desc->cleanup(restoredHost.instance);
    desc->cleanup(host.instance);
    dlclose(lib);
    std::filesystem::remove_all(tmpRoot);
    std::cout << "PiPedal state regression PASS: TTL mapPath/freePath, 64/65-byte SHA256, empty atom:String clear/restore, non-path control save, patch:Get sync\n";
    return 0;
}
