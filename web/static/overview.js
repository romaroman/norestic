import {drops, forecast, savings} from './metrics.js';

const el = id => document.getElementById(id);
const {series, today, zone, currency} = el('overview').dataset;
const repos = JSON.parse(series);
const number = n => n.toLocaleString('en-US');
const pct = n => (100 * n).toFixed(1) + '%';
const money = n => currency + ' ' + n.toFixed(n < .1 ? 3 : 2);
const duration = n => n >= 60000 ? (n / 60000).toFixed(1) + ' min' : +(n / 1000).toFixed(2) + ' s';
const bytes = n => {
    const i = Math.min(5, Math.floor(Math.log(Math.max(1, n)) / Math.log(1024)));
    return +(n / 1024 ** i).toFixed(2) + ' ' + ['B','KiB','MiB','GiB','TiB','PiB'][i];
};
const formats = {bytes, files: number, duration};
const clock = ms => new Date(ms).toISOString().slice(11, 19);
const text = (id, value) => { el(id).textContent = value; };
const total = (rows, field) => rows.reduce((sum, r) => sum + r[field], 0);
const plots = new Map();
const color = name => getComputedStyle(el('overview')).getPropertyValue('--' + name).trim();

function plot(id, option, empty = 'Waiting for a successful scan') {
    const host = el(id);
    if (!option) {
        plots.get(id)?.dispose();
        plots.delete(id);
        host.textContent = empty;
        return;
    }
    if (!plots.has(id)) {
        host.replaceChildren();
        plots.set(id, echarts.init(host, null, {renderer: 'svg'}));
    }
    const ink = color('bs-body-color');
    plots.get(id).setOption({
        aria: {enabled:true},
        animation: false,
        textStyle: {fontFamily:'system-ui, sans-serif', color:ink},
        grid: {left:6, top:16, right:18, bottom:5, containLabel:true},
        ...option,
        tooltip: {renderMode:'richText', confine:true, trigger:'axis', ...option.tooltip},
        xAxis: {axisLabel:{color:ink}, splitLine:{show:false}, ...option.xAxis},
        yAxis: {axisLabel:{color:ink}, splitLine:{lineStyle:{color:color('bs-border-color')}}, ...option.yAxis}
    }, true);
}

function line(id, rows, format, shade) {
    if (!rows.length) return plot(id, null, 'No measurements yet');
    const data = rows.map(([time, value]) => [Date.parse(time + 'Z'), value]);
    plot(id, {
        useUTC:true,
        xAxis: {type:'time', splitNumber:4, axisLabel:{hideOverlap:true, color:color('bs-body-color')}},
        yAxis: {type:'value', scale:true, splitNumber:4, axisLabel:{formatter:format, color:color('bs-body-color')}},
        tooltip: {renderMode:'richText', confine:true, trigger:'axis', formatter:items => {
            const [time, value] = items[0].value;
            return new Date(time).toISOString().slice(0,16).replace('T',' ') + '   ' + format(value);
        }},
        series: [{type:'line', data, symbol:'circle', symbolSize:7, showSymbol:data.length < 60,
            itemStyle:{color:shade}, areaStyle:{color:shade, opacity:.08}}]
    });
}

function bars(id, rows, format, shade, max) {
    if (!rows.length) return plot(id, null);
    if (id !== 'forecast') rows.sort((a,b) => b[1] - a[1]);
    el(id).style.height = Math.max(240, rows.length * 29) + 'px';
    plot(id, {
        grid:{left:8, top:4, right:95, bottom:4, containLabel:true},
        xAxis:{type:'value', show:false, max},
        yAxis:{type:'category', inverse:true, data:rows.map(r => r[0]), axisLine:{show:false}, axisTick:{show:false},
            axisLabel:{color:color('bs-body-color'), width:84, overflow:'truncate', interval:0}},
        tooltip:{renderMode:'richText', confine:true, trigger:'item', formatter:p => p.name + '   ' + format(p.value)},
        series:[{type:'bar', barMaxWidth:14, data:rows.map(r => r[1]), itemStyle:{color:shade, borderRadius:3},
            label:{show:true, position:'right', color:color('bs-body-color'), formatter:p => format(p.value)}}]
    });
}

function calendar() {
    const grid = el('calendar');
    const dates = Array.from({length:30}, (_,i) =>
        new Date(Date.parse(today) - (29-i)*86400000).toISOString().slice(0,10));
    function cell(label, cls, url, note) {
        const item = document.createElement(url ? 'a' : 'span');
        if (url) item.href = url;
        item.className = cls;
        item.textContent = label;
        if (note) {
            item.title = note;
            item.setAttribute('aria-label', note);
        }
        grid.append(item);
    }
    const alerts = el('alerts');
    function report(label, href) {
        const item = document.createElement('li');
        const link = document.createElement('a');
        link.href = href;
        link.textContent = label;
        item.append(link);
        alerts.append(item);
    }
    cell('Date', 'host day');
    for (const date of dates) cell(date.slice(-2), 'day', null, date);
    for (const r of repos) {
        const url = '/repositories/' + r.id + '/snapshots';
        cell(r.name, 'host', url, r.name);
        if (!r.enabled || r.status !== 'SUCCESS') report(r.name + ' · ' + (r.enabled ? r.status || 'Pending scan' : 'Disabled'), url);
        if (r.stale) {
            report(r.name + ' · Backup overdue', url);
        }
        const days = new Map();
        r.points.forEach((p, i) => {
            const date = p.time.slice(0,10);
            if (date < dates[0] || date > today) return;
            const flags = drops(r.points, i);
            const reason = flags.map(f => (f.field === 'bytes' ? 'Size' : 'Files') + ' −' + f.percent + '%').join(', ');
            const link = url + '/' + encodeURIComponent(p.id);
            if (reason) report(r.name + ' · ' + date + ' · ' + reason, link);
            const day = days.get(date);
            if (!day || (reason && !day.reason)) days.set(date, {reason, link, count:day?.count || 0});
            days.get(date).count++;
        });
        for (const date of dates) {
            const day = days.get(date);
            const name = r.name + ' · ' + date;
            if (!day) cell('', 'cell blank', null, name + ' · No retained snapshot');
            else cell(day.reason ? '!' : day.count > 1 ? day.count : '', day.reason ? 'cell drop' : 'cell',
                day.link, name + ' · ' + day.count + ' retained ' + day.reason);
        }
    }
    el('dates').scrollLeft = grid.scrollWidth;
    text('change-count', alerts.childElementCount ? '(' + alerts.childElementCount + ')' : '· None flagged');
    el('changes').open = alerts.childElementCount > 0;
}

function trend() {
    const r = repos[el('repo').selectedIndex];
    const key = el('measure').value;
    const rows = r.points.filter(p => p[key] != null).map(p => [p.time, p[key]]).reverse();
    const last = rows.at(-1);
    const format = formats[key];
    text('point-summary', last ? last[0].slice(0,10) + ' · ' + format(last[1]) + ' · ' + rows.length + (rows.length === 1 ? ' restore point' : ' restore points') : 'No snapshot data');
    line('trend', rows, format, color('ocean'));
}

function schedule() {
    const date = el('day').value;
    const jobs = repos.flatMap(r => r.points.filter(p => p.start?.startsWith(date) && p.duration != null)
        .map(p => ({name:r.name, start:Date.parse(p.start + 'Z'), duration:p.duration}))).sort((a,b) => a.start - b.start);
    text('timing', jobs.length + (jobs.length === 1 ? ' job · ' : ' jobs · ') + zone);
    if (!jobs.length) return plot('window', null, 'Waiting for backup timing data');
    const min = jobs[0].start;
    el('window').style.height = Math.max(240, jobs.length*29) + 'px';
    plot('window', {
        aria:{enabled:true, label:{description:jobs.map(j => j.name + ' ' + clock(j.start) + ' · ' + duration(j.duration)).join(', ')}},
        grid:{left:2, top:10, right:73, bottom:5, containLabel:true},
        xAxis:{type:'value', min, max:Math.max(...jobs.map(j => j.start + Math.max(j.duration,1000))),
            splitNumber:3, axisLabel:{formatter:clock, hideOverlap:true, color:color('bs-body-color')}},
        yAxis:{type:'category', inverse:true, data:jobs.map(j => j.name), axisLabel:{interval:0, color:color('bs-body-color'), width:78, overflow:'truncate'}},
        tooltip:{renderMode:'richText', trigger:'axis', confine:true, formatter:items => {
            const j = jobs[items[0].dataIndex];
            return j.name + '   ' + clock(j.start) + ' – ' + clock(j.start+j.duration) + '   ' + duration(j.duration);
        }},
        series:[
            {type:'bar', stack:'job', silent:true, itemStyle:{color:'transparent'}, data:jobs.map(j=>j.start)},
            {type:'bar', stack:'job', barMinHeight:3, barMaxWidth:13, itemStyle:{color:color('teal'),borderRadius:3},
                data:jobs.map(j=>j.duration), label:{show:true, position:'right', color:color('bs-body-color'), formatter:p=>duration(p.value)}}
        ]
    });
}

function growth() {
    const r = repos[el('history-repo').selectedIndex];
    const latest = r.history[0];
    const count = r.history.length;
    text('growth-hint', !latest ? 'No successful scans yet' :
        bytes(latest.raw) + ' · ' + (count === 1 ? 'First scan' :
            (r.history.every(h => h.raw === latest.raw) ? 'Unchanged across ' : '') + count + ' scans'));
    line('history', r.history.map(h => [h.time,h.raw]).reverse(), bytes, color('teal'));
}

function draw() {
    const measured = repos.filter(r => r.history.length);
    const efficient = measured.filter(r => savings(r.history[0]) != null);
    bars('volume', measured.map(r => [r.name,r.history[0].raw]), bytes, color('ocean'));
    bars('dedup', efficient.map(r => [r.name,savings(r.history[0])]), pct, color('teal'), 1);
    const samples = measured.map(r => r.history[0]);
    text('storage', samples.length ? bytes(total(samples,'raw')) : '—');
    text('savings', efficient.length === repos.length ?
        pct(savings({logical:total(samples,'logical'), unique:total(samples,'unique')})) : '—');
    const latest = repos.map(r=>r.points[0]).filter(p=>p?.bytes!=null);
    text('latest', latest.length===repos.length ? bytes(total(latest,'bytes')) : '—');
    text('snapshotCount', number(repos.reduce((n,r) => n+r.points.length,0)));
    const priced = repos.filter(r=>r.rate > 0);
    if (el('forecast') && priced.every(r=>r.history.length)) {
        const {cost,trending} = forecast(priced);
        bars('forecast', cost.map((c,i) => ['Days '+(i*30+1)+'–'+(i*30+30),c]), money, color('ocean'));
        text('forecast-note', '7–30 day growth trends available for ' + trending + ' of ' + priced.length + ' priced repositories. Others use current size.');
    } else if (el('forecast')) plot('forecast',null,'Waiting for priced repository sizes');
    trend();
    schedule();
    growth();
}

if (repos.length) {
    try {
        for (const r of repos) {
            el('repo').add(new Option(r.name,r.id));
            el('history-repo').add(new Option(r.name,r.id));
        }
        const days = new Set(repos.flatMap(r => r.points.filter(p => p.start).map(p => p.start.slice(0,10))));
        for (const date of [...days].sort().reverse()) el('day').add(new Option(date,date));
        calendar();
        draw();
        el('repo').onchange = el('measure').onchange = trend;
        el('day').onchange = schedule;
        el('history-repo').onchange = growth;
        new ResizeObserver(() => plots.forEach(p => p.resize())).observe(el('overview'));
        window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change',draw);
    } catch (err) {
        el('chart-error').hidden = false;
        console.error(err);
    }
}
