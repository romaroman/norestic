// Snapshot and scan arrays are newest first.
export function drops(points, index) {
    const changes = [];
    const previous = points.slice(index + 1, index + 4);
    if (previous.length < 3) return changes;
    for (const field of ['bytes', 'files']) {
        const values = previous.map(p => p[field]);
        const current = points[index][field];
        if (current == null || values.some(v => v == null)) continue;
        const median = values.sort((a, b) => a - b)[1];
        if (median > 0 && current <= median * .8) {
            changes.push({field, percent: Math.round(100 * (1 - current / median))});
        }
    }
    return changes;
}

export function savings(sample) {
    if (!sample?.logical || !sample.unique) return null;
    // Unique blob bytes include tree metadata, which can exceed logical bytes on tiny repositories.
    return Math.max(0, 1 - sample.unique / sample.logical);
}

export function forecast(repos) {
    const day = 86400000;
    const totals = [0, 0, 0];
    let trending = 0;
    for (const {history, rate} of repos) {
        const latest = history[0];
        if (!latest) continue;
        let daily = 0;
        const age = s => (Date.parse(latest.time + 'Z') - Date.parse(s.time + 'Z')) / day;
        const base = history.findLast(s => age(s) <= 30);
        if (age(base) >= 7) {
            daily = (latest.raw - base.raw) / age(base);
            trending++;
        }
        // A repository can shrink to zero, but cannot offset another host's storage.
        for (let d = 0; d < 90; d++) {
            totals[Math.floor(d / 30)] += rate * Math.max(0, latest.raw + daily * (d + .5));
        }
    }
    const cost = totals.map(sum => sum / 30 / 1e12);
    return {cost, trending};
}
