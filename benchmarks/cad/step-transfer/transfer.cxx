// One process per fixture. Output is a binary B-rep, before tessellation.
#include "grid.hxx"
#include <BinTools.hxx>
#include <Interface_Static.hxx>
#include <STEPControl_Reader.hxx>
#include <TopExp_Explorer.hxx>

#include <chrono>
#include <fstream>
#include <iostream>
#include <string>

using Clock = std::chrono::steady_clock;

static auto micros(Clock::time_point a, Clock::time_point b) {
    return std::chrono::duration_cast<std::chrono::microseconds>(b - a).count();
}

static int count(const TopoDS_Shape& shape, TopAbs_ShapeEnum type) {
    int total = 0;
    for (TopExp_Explorer it(shape, type); it.More(); it.Next()) {
        ++total;
    }
    return total;
}

int main(int argc, char** argv) {
    if (argc != 4 || (std::string(argv[1]) != "1" && std::string(argv[1]) != "4")) {
        std::cerr << "usage: transfer THREADS INPUT.step OUTPUT.brep\n";
        return 2;
    }
    const int threads = std::stoi(argv[1]);
    gridPool = OSD_ThreadPool::DefaultPool(threads).get();
    gridPool->Init(threads);
    STEPControl_Reader reader;
    if (!Interface_Static::SetCVal("xstep.cascade.unit", "MM")) {
        return 3;
    }
    const auto start = Clock::now();
    if (reader.ReadFile(argv[2]) != IFSelect_RetDone) {
        return 4;
    }
    const auto loaded = Clock::now();
    // Match the preview helper's continuity setting for all variants.
    if (!Interface_Static::SetRVal("read.encoderegularity.angle", 0.0)) {
        return 5;
    }
    const auto begin = Clock::now();
    const int roots = reader.TransferRoots();
    const auto shape = reader.OneShape();
    const auto end = Clock::now();
    if (roots <= 0 || roots != reader.NbRootsForTransfer() || shape.IsNull()) {
        return 6;
    }
    std::ofstream file(argv[3], std::ios::binary);
    BinTools::Write(shape, file);
    file.close();
    if (!file) {
        return 7;
    }
    std::cout << "RESULT " << micros(start, loaded) << " " << micros(begin, end)
              << " " << roots << " " << count(shape, TopAbs_SOLID)
              << " " << count(shape, TopAbs_FACE) << " " << gridCalls
              << " " << parallelGrids << "\n";
}
