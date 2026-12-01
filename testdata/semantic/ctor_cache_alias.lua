local function f()
    local prev
    local ids=0
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        local a=rec
        if prev and rawequal(prev,a) then
            ids=ids+1
        end
        prev=a
        sum=sum+a.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum,ids
end
return f()
